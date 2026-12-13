"use client";

import React, { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { CheckCircle2, AlertCircle } from "lucide-react";
import { useAuth } from "@/lib/auth";
import { api, ApiError, Breadcrumb, FileItem, Folder } from "@/lib/api";
import { Navbar } from "@/components/Navbar";
import { SyncStatusBar } from "@/components/SyncStatusBar";
import { FileTree } from "@/components/FileTree";
import { UploadModal } from "@/components/UploadModal";
import { NewFolderModal } from "@/components/NewFolderModal";
import { VersionDrawer } from "@/components/VersionDrawer";

export default function DashboardPage() {
  const { user, loading: authLoading } = useAuth();
  const router = useRouter();

  const [currentFolderId, setCurrentFolderId] = useState<string | null>(null);
  const [currentFolder, setCurrentFolder] = useState<Folder | null>(null);
  const [breadcrumbs, setBreadcrumbs] = useState<Breadcrumb[]>([]);
  const [folders, setFolders] = useState<Folder[]>([]);
  const [files, setFiles] = useState<FileItem[]>([]);
  const [includeArchived, setIncludeArchived] = useState(false);
  const [loading, setLoading] = useState(true);

  const [showUpload, setShowUpload] = useState(false);
  const [showNewFolder, setShowNewFolder] = useState(false);
  const [versionFile, setVersionFile] = useState<FileItem | null>(null);
  const [toast, setToast] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  useEffect(() => {
    if (!authLoading && !user) {
      router.replace("/login");
    }
  }, [user, authLoading, router]);

  const showToast = useCallback((type: "ok" | "err", text: string) => {
    setToast({ type, text });
    setTimeout(() => {
      setToast((prev) => (prev?.text === text ? null : prev));
    }, 5000);
  }, []);

  const loadDirectory = useCallback(
    async (folderId: string | null, archived: boolean) => {
      setLoading(true);
      try {
        const res = await api.listFolders(folderId, archived);
        setCurrentFolder(res.current_folder);
        setBreadcrumbs(res.breadcrumbs);
        setFolders(res.folders);
        setFiles(res.files);
      } catch (err) {
        showToast("err", err instanceof ApiError ? err.message : "Failed to load directory");
      } finally {
        setLoading(false);
      }
    },
    [showToast]
  );

  useEffect(() => {
    if (user) {
      loadDirectory(currentFolderId, includeArchived);
    }
  }, [user, currentFolderId, includeArchived, loadDirectory]);

  const handleDownload = async (file: FileItem) => {
    try {
      const servedBy = await api.downloadFile(file.id, file.name);
      showToast("ok", `Downloaded ${file.name} (served by ${servedBy})`);
    } catch (err) {
      showToast("err", err instanceof ApiError ? err.message : "Download failed");
    }
  };

  const handleDelete = async (file: FileItem) => {
    if (
      !window.confirm(
        `Remove "${file.name}" from active servers (S1 & S2)? Its versions will remain safely archived on Server 3.`
      )
    ) {
      return;
    }
    try {
      const res = await api.deleteFile(file.id);
      showToast("ok", res.message);
      loadDirectory(currentFolderId, includeArchived);
    } catch (err) {
      showToast("err", err instanceof ApiError ? err.message : "Delete failed");
    }
  };

  if (authLoading || !user) {
    return (
      <div className="flex min-h-screen items-center justify-center font-mono text-sm text-slate-400">
        Loading workspace...
      </div>
    );
  }

  const isAdmin = user.role === "ADMIN";
  const pathLabel =
    breadcrumbs.length > 0 ? `/${breadcrumbs.map((b) => b.name).join("/")}/` : "/";

  return (
    <div className="min-h-screen bg-[#0b0f17]">
      <Navbar />

      <main className="mx-auto max-w-7xl space-y-5 px-4 py-6 sm:px-6">
        {toast && (
          <div
            className={`flex items-center gap-2 rounded-xl border px-4 py-3 text-xs font-medium ${
              toast.type === "ok"
                ? "border-emerald-500/40 bg-emerald-950/50 text-emerald-200"
                : "border-rose-500/40 bg-rose-950/50 text-rose-200"
            }`}
          >
            {toast.type === "ok" ? (
              <CheckCircle2 className="h-4 w-4 shrink-0 text-emerald-400" />
            ) : (
              <AlertCircle className="h-4 w-4 shrink-0 text-rose-400" />
            )}
            <span>{toast.text}</span>
          </div>
        )}

        <SyncStatusBar
          isAdmin={isAdmin}
          onSyncCompleted={() => loadDirectory(currentFolderId, includeArchived)}
        />

        <FileTree
          currentFolder={currentFolder}
          breadcrumbs={breadcrumbs}
          folders={folders}
          files={files}
          loading={loading}
          isAdmin={isAdmin}
          includeArchived={includeArchived}
          onToggleArchived={(val) => setIncludeArchived(val)}
          onNavigateFolder={(id) => setCurrentFolderId(id)}
          onOpenNewFolder={() => setShowNewFolder(true)}
          onOpenUpload={() => setShowUpload(true)}
          onDownloadFile={handleDownload}
          onOpenVersions={(file) => setVersionFile(file)}
          onDeleteFile={handleDelete}
        />
      </main>

      {showNewFolder && currentFolder && (
        <NewFolderModal
          parentId={currentFolder.id}
          parentPathLabel={pathLabel}
          onClose={() => setShowNewFolder(false)}
          onCreated={() => {
            showToast("ok", "Folder created on Postgres, Server 1 & Server 2");
            loadDirectory(currentFolderId, includeArchived);
          }}
        />
      )}

      {showUpload && currentFolder && (
        <UploadModal
          folderId={currentFolder.id}
          folderPathLabel={pathLabel}
          onClose={() => setShowUpload(false)}
          onUploaded={(msg) => {
            showToast("ok", msg);
            loadDirectory(currentFolderId, includeArchived);
          }}
        />
      )}

      {versionFile && (
        <VersionDrawer
          file={versionFile}
          isAdmin={isAdmin}
          onClose={() => setVersionFile(null)}
          onRestored={(msg) => {
            showToast("ok", msg);
            loadDirectory(currentFolderId, includeArchived);
          }}
        />
      )}
    </div>
  );
}
