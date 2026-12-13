"use client";

import React from "react";
import {
  Folder as FolderIcon,
  FileText,
  Download,
  History,
  Trash2,
  FolderPlus,
  Upload,
  ChevronRight,
  Archive,
  ArrowUp,
} from "lucide-react";
import { Breadcrumb, FileItem, Folder, formatBytes, formatTimestamp } from "@/lib/api";

interface FileTreeProps {
  currentFolder: Folder | null;
  breadcrumbs: Breadcrumb[];
  folders: Folder[];
  files: FileItem[];
  loading: boolean;
  isAdmin: boolean;
  includeArchived: boolean;
  onToggleArchived: (value: boolean) => void;
  onNavigateFolder: (folderId: string | null) => void;
  onOpenNewFolder: () => void;
  onOpenUpload: () => void;
  onDownloadFile: (file: FileItem) => void;
  onOpenVersions: (file: FileItem) => void;
  onDeleteFile: (file: FileItem) => void;
}

export function FileTree({
  currentFolder,
  breadcrumbs,
  folders,
  files,
  loading,
  isAdmin,
  includeArchived,
  onToggleArchived,
  onNavigateFolder,
  onOpenNewFolder,
  onOpenUpload,
  onDownloadFile,
  onOpenVersions,
  onDeleteFile,
}: FileTreeProps) {
  const canCreateOrUpload = currentFolder !== null;

  const handleGoUp = () => {
    if (!currentFolder) return;
    if (currentFolder.parent_id) {
      onNavigateFolder(currentFolder.parent_id);
    } else if (isAdmin) {
      onNavigateFolder(null);
    }
  };

  return (
    <div className="overflow-hidden rounded-xl border border-slate-800 bg-slate-900/70">
      {/* Top Linux-style path bar & actions toolbar */}
      <div className="flex flex-col gap-3 border-b border-slate-800 bg-slate-950/60 px-4 py-3 md:flex-row md:items-center md:justify-between">
        <div className="flex flex-wrap items-center gap-1 font-mono text-sm">
          <button
            onClick={() => onNavigateFolder(isAdmin ? null : breadcrumbs[0]?.id ?? null)}
            className="rounded px-1.5 py-0.5 text-emerald-400 transition hover:bg-slate-800"
          >
            /
          </button>
          {breadcrumbs.map((crumb, idx) => (
            <React.Fragment key={crumb.id}>
              {idx > 0 && <ChevronRight className="h-3.5 w-3.5 text-slate-600" />}
              <button
                onClick={() => onNavigateFolder(crumb.id)}
                className={`rounded px-1.5 py-0.5 transition hover:bg-slate-800 ${
                  idx === breadcrumbs.length - 1
                    ? "font-semibold text-white"
                    : "text-slate-300"
                }`}
              >
                {crumb.name}
              </button>
              <span className="text-slate-600">/</span>
            </React.Fragment>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <label className="flex cursor-pointer items-center gap-2 rounded-lg border border-slate-800 bg-slate-900 px-3 py-1.5 text-xs text-slate-300 transition hover:border-slate-700">
            <input
              type="checkbox"
              checked={includeArchived}
              onChange={(e) => onToggleArchived(e.target.checked)}
              className="h-3.5 w-3.5 rounded border-slate-600 bg-slate-950 text-emerald-500 focus:ring-emerald-500"
            />
            <Archive className="h-3.5 w-3.5 text-amber-400" />
            <span>Archived / Deleted</span>
          </label>

          <button
            onClick={onOpenNewFolder}
            disabled={!canCreateOrUpload}
            title={canCreateOrUpload ? "Create subfolder" : "Enter a department folder first"}
            className="flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs font-medium text-slate-200 transition hover:bg-slate-700 disabled:cursor-not-allowed disabled:opacity-40"
          >
            <FolderPlus className="h-3.5 w-3.5" />
            New Folder
          </button>

          <button
            onClick={onOpenUpload}
            disabled={!canCreateOrUpload}
            title={canCreateOrUpload ? "Upload file to S1, S2 & S3" : "Enter a department folder first"}
            className="flex items-center gap-1.5 rounded-lg bg-sky-600 px-3 py-1.5 text-xs font-semibold text-white transition hover:bg-sky-500 disabled:cursor-not-allowed disabled:opacity-40"
          >
            <Upload className="h-3.5 w-3.5" />
            Upload File
          </button>
        </div>
      </div>

      {/* Directory Table */}
      <div className="overflow-x-auto">
        <table className="w-full text-left text-xs">
          <thead className="border-b border-slate-800 bg-slate-950/40 font-mono text-[11px] uppercase tracking-wider text-slate-400">
            <tr>
              <th className="px-4 py-2.5">Mode</th>
              <th className="px-4 py-2.5">Name</th>
              <th className="px-4 py-2.5">Version</th>
              <th className="px-4 py-2.5">Size</th>
              <th className="px-4 py-2.5">SHA-256</th>
              <th className="px-4 py-2.5">Modified</th>
              <th className="px-4 py-2.5 text-right">Actions</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-800/70">
            {currentFolder && (currentFolder.parent_id || isAdmin) && (
              <tr
                onClick={handleGoUp}
                className="cursor-pointer transition hover:bg-slate-800/40"
              >
                <td className="px-4 py-2.5 font-mono text-slate-500">drwxr-xr-x</td>
                <td className="px-4 py-2.5 font-mono text-slate-300" colSpan={6}>
                  <span className="inline-flex items-center gap-2">
                    <ArrowUp className="h-3.5 w-3.5 text-slate-400" />
                    ..
                  </span>
                </td>
              </tr>
            )}

            {loading ? (
              <tr>
                <td colSpan={7} className="px-4 py-10 text-center font-mono text-slate-400">
                  Loading directory contents...
                </td>
              </tr>
            ) : folders.length === 0 && files.length === 0 ? (
              <tr>
                <td colSpan={7} className="px-4 py-10 text-center text-slate-400">
                  {currentFolder
                    ? "This directory is empty. Create a subfolder or upload a file."
                    : isAdmin
                    ? "No departments found yet. Go to Admin to create your first department."
                    : "No department folder assigned to your account."}
                </td>
              </tr>
            ) : (
              <>
                {folders.map((folder) => (
                  <tr
                    key={folder.id}
                    onClick={() => onNavigateFolder(folder.id)}
                    className="cursor-pointer transition hover:bg-slate-800/50"
                  >
                    <td className="whitespace-nowrap px-4 py-2.5 font-mono text-sky-400">
                      drwxr-xr-x
                    </td>
                    <td className="px-4 py-2.5 font-mono font-medium text-white">
                      <span className="inline-flex items-center gap-2">
                        <FolderIcon className="h-4 w-4 text-sky-400" />
                        {folder.name}/
                      </span>
                    </td>
                    <td className="px-4 py-2.5 font-mono text-slate-500">—</td>
                    <td className="px-4 py-2.5 font-mono text-slate-500">—</td>
                    <td className="px-4 py-2.5 font-mono text-slate-500">—</td>
                    <td className="whitespace-nowrap px-4 py-2.5 font-mono text-slate-400">
                      {formatTimestamp(folder.created_at)}
                    </td>
                    <td className="px-4 py-2.5 text-right font-mono text-slate-500">
                      Open →
                    </td>
                  </tr>
                ))}

                {files.map((file) => {
                  const isArchived = file.status === "ARCHIVED";
                  return (
                    <tr
                      key={file.id}
                      className={`transition hover:bg-slate-800/40 ${
                        isArchived ? "bg-amber-950/15 opacity-80" : ""
                      }`}
                    >
                      <td className="whitespace-nowrap px-4 py-2.5 font-mono">
                        {isArchived ? (
                          <span className="text-amber-400">-r--r--r--</span>
                        ) : (
                          <span className="text-emerald-400">-rw-r--r--</span>
                        )}
                      </td>
                      <td className="px-4 py-2.5 font-mono text-slate-100">
                        <div className="flex items-center gap-2">
                          <FileText
                            className={`h-4 w-4 shrink-0 ${
                              isArchived ? "text-amber-400" : "text-slate-400"
                            }`}
                          />
                          <span className={isArchived ? "line-through text-slate-400" : ""}>
                            {file.name}
                          </span>
                          {isArchived && (
                            <span className="rounded bg-amber-500/20 px-1.5 py-0.5 text-[10px] font-semibold text-amber-300">
                              ARCHIVED (S3)
                            </span>
                          )}
                        </div>
                      </td>
                      <td className="whitespace-nowrap px-4 py-2.5 font-mono">
                        <span className="rounded bg-slate-800 px-1.5 py-0.5 text-[11px] text-slate-200">
                          v{file.version_number}
                        </span>
                        {file.version_count > 1 && (
                          <span className="ml-1 text-[10px] text-slate-500">
                            ({file.version_count})
                          </span>
                        )}
                      </td>
                      <td className="whitespace-nowrap px-4 py-2.5 font-mono text-slate-300">
                        {formatBytes(file.size_bytes)}
                      </td>
                      <td
                        className="whitespace-nowrap px-4 py-2.5 font-mono text-slate-400"
                        title={file.sha256_hash}
                      >
                        {file.sha256_hash ? `${file.sha256_hash.slice(0, 12)}…` : "—"}
                      </td>
                      <td className="whitespace-nowrap px-4 py-2.5 font-mono text-slate-400">
                        {formatTimestamp(file.updated_at)}
                      </td>
                      <td className="whitespace-nowrap px-4 py-2.5 text-right">
                        <div className="inline-flex items-center gap-1.5">
                          {(!isArchived || isAdmin) && (
                            <button
                              onClick={() => onDownloadFile(file)}
                              className="inline-flex items-center gap-1 rounded border border-slate-700 bg-slate-800 px-2 py-1 text-[11px] text-slate-200 transition hover:bg-slate-700"
                              title={
                                isArchived
                                  ? "Admin download from Server 3 archive"
                                  : "Download (S1 with failover to S2/S3)"
                              }
                            >
                              <Download className="h-3 w-3" />
                              Download
                            </button>
                          )}

                          <button
                            onClick={() => onOpenVersions(file)}
                            className="inline-flex items-center gap-1 rounded border border-slate-700 bg-slate-800 px-2 py-1 text-[11px] text-sky-300 transition hover:bg-slate-700"
                            title="View Server 3 version history"
                          >
                            <History className="h-3 w-3" />
                            Versions
                          </button>

                          {!isArchived && (
                            <button
                              onClick={() => onDeleteFile(file)}
                              className="inline-flex items-center gap-1 rounded border border-rose-500/30 bg-rose-950/40 px-2 py-1 text-[11px] text-rose-300 transition hover:bg-rose-900/50"
                              title="Remove from S1 & S2 (preserves S3 archive)"
                            >
                              <Trash2 className="h-3 w-3" />
                              Delete
                            </button>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </>
            )}
          </tbody>
        </table>
      </div>
    </div>
  );
}
