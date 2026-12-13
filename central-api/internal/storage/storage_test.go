package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"testing"
)

func TestCleanName(t *testing.T) {
	valid := []string{"report.pdf", "2026_specs", "my file (1).txt", ".env.example"}
	for _, name := range valid {
		got, err := CleanName(name)
		if err != nil {
			t.Errorf("expected %q to be valid, got error: %v", name, err)
		}
		if got == "" {
			t.Errorf("expected non-empty clean name for %q", name)
		}
	}

	invalid := []string{"", "   ", ".", "..", "../secret", "a/b", `a\b`, "bad\x00name"}
	for _, name := range invalid {
		if _, err := CleanName(name); err == nil {
			t.Errorf("expected %q to be rejected", name)
		}
	}
}

func TestBuildStoragePath(t *testing.T) {
	p, err := BuildStoragePath("engineering/2026/design.pdf")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p != "/storage/engineering/2026/design.pdf" {
		t.Errorf("got %q, want /storage/engineering/2026/design.pdf", p)
	}

	if _, err := BuildStoragePath("/"); err == nil {
		t.Errorf("expected root-only path to fail")
	}

	mirror := ArchiveVersionRelPath("engineering/Private folder", "report.pdf", 2)
	if mirror != "engineering/Private folder/v2_report.pdf" {
		t.Errorf("got %q, want engineering/Private folder/v2_report.pdf", mirror)
	}
}

func TestSpoolAndHash(t *testing.T) {
	payload := []byte("distributed-file-sync-archive-payload-2026")
	expected := sha256.Sum256(payload)
	expectedHex := hex.EncodeToString(expected[:])

	tmpPath, gotHex, gotSize, cleanup, err := SpoolAndHash(bytes.NewReader(payload), 1024)
	if err != nil {
		t.Fatalf("SpoolAndHash failed: %v", err)
	}
	defer cleanup()

	if gotHex != expectedHex {
		t.Errorf("hash mismatch: got %s, want %s", gotHex, expectedHex)
	}
	if gotSize != int64(len(payload)) {
		t.Errorf("size mismatch: got %d, want %d", gotSize, len(payload))
	}

	raw, err := os.ReadFile(tmpPath)
	if err != nil {
		t.Fatalf("read temp file: %v", err)
	}
	if !bytes.Equal(raw, payload) {
		t.Errorf("spooled file content mismatch")
	}

	cleanup()
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Errorf("expected temp file to be removed after cleanup")
	}
}

func TestSpoolAndHashLimitExceeded(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 200)
	_, _, _, _, err := SpoolAndHash(bytes.NewReader(payload), 100)
	if !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("expected ErrFileTooLarge, got %v", err)
	}
}
