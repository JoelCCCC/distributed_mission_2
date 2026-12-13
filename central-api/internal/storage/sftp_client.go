package storage

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"distributed_mission_2/central-api/internal/config"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const StorageRoot = "/storage"

type RemoteFileInfo struct {
	FullPath string
	Size     int64
	ModTime  time.Time
}

type NodeClient struct {
	cfg        config.SFTPNodeConfig
	mu         sync.Mutex
	sshClient  *ssh.Client
	sftpClient *sftp.Client
}

func NewNodeClient(cfg config.SFTPNodeConfig) *NodeClient {
	return &NodeClient{cfg: cfg}
}

func (n *NodeClient) Name() string {
	return n.cfg.Name
}

func (n *NodeClient) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closeLocked()
}

func (n *NodeClient) closeLocked() {
	if n.sftpClient != nil {
		_ = n.sftpClient.Close()
		n.sftpClient = nil
	}
	if n.sshClient != nil {
		_ = n.sshClient.Close()
		n.sshClient = nil
	}
}

func (n *NodeClient) getClient() (*sftp.Client, error) {
	n.mu.Lock()
	defer n.mu.Unlock()

	if n.sftpClient != nil {
		return n.sftpClient, nil
	}

	sshCfg := &ssh.ClientConfig{
		User: n.cfg.User,
		Auth: []ssh.AuthMethod{
			ssh.Password(n.cfg.Pass),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}

	addr := net.JoinHostPort(n.cfg.Host, n.cfg.Port)
	sshConn, err := ssh.Dial("tcp", addr, sshCfg)
	if err != nil {
		return nil, fmt.Errorf("%s ssh dial %s: %w", n.cfg.Name, addr, err)
	}

	sc, err := sftp.NewClient(sshConn)
	if err != nil {
		_ = sshConn.Close()
		return nil, fmt.Errorf("%s sftp client init: %w", n.cfg.Name, err)
	}

	n.sshClient = sshConn
	n.sftpClient = sc
	return sc, nil
}

func (n *NodeClient) resetIfSame(sc *sftp.Client) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.sftpClient == sc {
		n.closeLocked()
	}
}

func (n *NodeClient) withClient(fn func(sc *sftp.Client) error) error {
	sc, err := n.getClient()
	if err != nil {
		return err
	}
	err = fn(sc)
	if err == nil {
		return nil
	}
	if os.IsNotExist(err) || os.IsPermission(err) {
		return err
	}
	// Check if connection is broken; if so reconnect and retry once.
	if _, pingErr := sc.Getwd(); pingErr != nil {
		n.resetIfSame(sc)
		sc2, dialErr := n.getClient()
		if dialErr != nil {
			return fmt.Errorf("%s reconnect failed after %v: %w", n.cfg.Name, err, dialErr)
		}
		return fn(sc2)
	}
	return err
}

// CleanName validates a single folder or file name (no path separators or traversal).
func CleanName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", errors.New("name cannot be empty")
	}
	if trimmed == "." || trimmed == ".." {
		return "", errors.New("invalid name")
	}
	if strings.ContainsAny(trimmed, "/\\\x00") {
		return "", errors.New("name cannot contain path separators or null bytes")
	}
	if len(trimmed) > 255 {
		return "", errors.New("name exceeds 255 characters")
	}
	return trimmed, nil
}

// BuildStoragePath safely joins relative POSIX segments under /storage.
func BuildStoragePath(relPath string) (string, error) {
	cleaned := path.Clean("/" + strings.TrimPrefix(relPath, "/"))
	if cleaned == "/" || strings.HasPrefix(cleaned, "/..") {
		return "", fmt.Errorf("invalid relative storage path: %q", relPath)
	}
	return path.Join(StorageRoot, cleaned), nil
}

func (n *NodeClient) Ping() error {
	return n.withClient(func(sc *sftp.Client) error {
		_, err := sc.Stat(StorageRoot)
		return err
	})
}

func (n *NodeClient) EnsureDir(remotePath string) error {
	return n.withClient(func(sc *sftp.Client) error {
		return sc.MkdirAll(remotePath)
	})
}

func (n *NodeClient) Stat(remotePath string) (os.FileInfo, error) {
	var info os.FileInfo
	err := n.withClient(func(sc *sftp.Client) error {
		var statErr error
		info, statErr = sc.Stat(remotePath)
		return statErr
	})
	return info, err
}

func (n *NodeClient) Remove(remotePath string) error {
	err := n.withClient(func(sc *sftp.Client) error {
		rmErr := sc.Remove(remotePath)
		if os.IsNotExist(rmErr) {
			return nil
		}
		return rmErr
	})
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// AtomicUploadFromFile uploads a local file via a temporary .part file and atomically renames it into place.
func (n *NodeClient) AtomicUploadFromFile(localPath, remotePath string) error {
	return n.withClient(func(sc *sftp.Client) error {
		parent := path.Dir(remotePath)
		if err := sc.MkdirAll(parent); err != nil {
			return fmt.Errorf("%s mkdir %s: %w", n.cfg.Name, parent, err)
		}

		src, err := os.Open(localPath)
		if err != nil {
			return fmt.Errorf("open local temp file: %w", err)
		}
		defer src.Close()

		partPath := fmt.Sprintf("%s.%s.part", remotePath, randomHex(6))
		dst, err := sc.Create(partPath)
		if err != nil {
			return fmt.Errorf("%s create part %s: %w", n.cfg.Name, partPath, err)
		}

		if _, err := io.Copy(dst, src); err != nil {
			_ = dst.Close()
			_ = sc.Remove(partPath)
			return fmt.Errorf("%s write part %s: %w", n.cfg.Name, partPath, err)
		}
		if err := dst.Close(); err != nil {
			_ = sc.Remove(partPath)
			return fmt.Errorf("%s close part %s: %w", n.cfg.Name, partPath, err)
		}

		// Atomic POSIX rename (overwrites existing destination atomically on OpenSSH).
		if err := sc.PosixRename(partPath, remotePath); err != nil {
			// Fallback for SFTP servers without posix-rename@openssh.com.
			_ = sc.Remove(remotePath)
			if renameErr := sc.Rename(partPath, remotePath); renameErr != nil {
				_ = sc.Remove(partPath)
				return fmt.Errorf("%s rename %s -> %s: %w", n.cfg.Name, partPath, remotePath, renameErr)
			}
		}
		return nil
	})
}

// OpenRead opens a remote file for streaming download. Caller must close the returned ReadCloser.
func (n *NodeClient) OpenRead(remotePath string) (io.ReadCloser, os.FileInfo, error) {
	var (
		rf   *sftp.File
		info os.FileInfo
	)
	err := n.withClient(func(sc *sftp.Client) error {
		f, openErr := sc.Open(remotePath)
		if openErr != nil {
			return openErr
		}
		st, statErr := f.Stat()
		if statErr != nil {
			_ = f.Close()
			return statErr
		}
		rf = f
		info = st
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return rf, info, nil
}

// DownloadToTempFile downloads a remote file into a local temp file while computing its SHA-256 hash.
func (n *NodeClient) DownloadToTempFile(remotePath string) (string, string, int64, func(), error) {
	rc, _, err := n.OpenRead(remotePath)
	if err != nil {
		return "", "", 0, nil, err
	}
	defer rc.Close()

	tmpFile, err := os.CreateTemp("", "filesync-dl-*")
	if err != nil {
		return "", "", 0, nil, fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmpFile.Name()
	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	size, err := io.Copy(tmpFile, io.TeeReader(rc, hasher))
	closeErr := tmpFile.Close()
	if err != nil {
		cleanup()
		return "", "", 0, nil, fmt.Errorf("%s download %s: %w", n.cfg.Name, remotePath, err)
	}
	if closeErr != nil {
		cleanup()
		return "", "", 0, nil, closeErr
	}

	return tmpPath, hex.EncodeToString(hasher.Sum(nil)), size, cleanup, nil
}

// WalkFiles recursively enumerates all regular files under remoteRoot.
func (n *NodeClient) WalkFiles(remoteRoot string) ([]RemoteFileInfo, error) {
	var files []RemoteFileInfo
	err := n.withClient(func(sc *sftp.Client) error {
		if _, statErr := sc.Stat(remoteRoot); statErr != nil {
			if os.IsNotExist(statErr) {
				files = nil
				return nil
			}
			return statErr
		}

		var collected []RemoteFileInfo
		walker := sc.Walk(remoteRoot)
		for walker.Step() {
			if walkErr := walker.Err(); walkErr != nil {
				if os.IsNotExist(walkErr) {
					continue
				}
				return walkErr
			}
			st := walker.Stat()
			if st == nil || st.IsDir() {
				continue
			}
			collected = append(collected, RemoteFileInfo{
				FullPath: path.Clean(walker.Path()),
				Size:     st.Size(),
				ModTime:  st.ModTime(),
			})
		}
		files = collected
		return nil
	})
	return files, err
}

func randomHex(numBytes int) string {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
