"use client";

import React, { useEffect, useState } from "react";
import { X, RotateCcw, Download, ShieldAlert, Archive, CheckCircle2 } from "lucide-react";
import { api, ApiError, FileItem, FileVersion, formatBytes, formatTimestamp } from "@/lib/api";

interface VersionDrawerProps {
  file: FileItem;
  isAdmin: boolean;
  onClose: () => void;
  onRestored: (message: string) => void;
}

export function VersionDrawer({ file, isAdmin, onClose, onRestored }: VersionDrawerProps) {
  const [versions, setVersions] = useState<FileVersion[]>([]);
  const [fileStatus, setFileStatus] = useState<"ACTIVE" | "ARCHIVED">(file.status);
  const [loading, setLoading] = useState(true);
  const [restoringId, setRestoringId] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    let active = true;
    const load = async () => {
      setLoading(true);
      setError(null);
      try {
        const res = await api.listVersions(file.id);
        if (active) {
          setVersions(res.versions);
          setFileStatus(res.status);
        }
      } catch (err) {
        if (active) {
          setError(err instanceof ApiError ? err.message : "Failed to load versions");
        }
      } finally {
        if (active) setLoading(false);
      }
    };
    load();
    return () => {
      active = false;
    };
  }, [file.id]);

  const handleRestore = async (v: FileVersion) => {
    if (!isAdmin) return;
    setError(null);
    setRestoringId(v.id);
    try {
      const res = await api.restoreVersion(file.id, v.id);
      onRestored(res.message);
      onClose();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Restore failed");
    } finally {
      setRestoringId(null);
    }
  };

  const handleDownloadVersion = async (v: FileVersion) => {
    try {
      await api.downloadFile(file.id, `v${v.version_number}_${file.name}`, v.id);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Download failed");
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex justify-end bg-black/60 backdrop-blur-sm">
      <div className="flex h-full w-full max-w-lg flex-col border-l border-slate-800 bg-slate-900 shadow-2xl">
        <div className="flex items-start justify-between border-b border-slate-800 px-6 py-4">
          <div>
            <div className="flex items-center gap-2">
              <Archive className="h-4 w-4 text-sky-400" />
              <h3 className="font-mono text-sm font-bold text-white">{file.name}</h3>
            </div>
            <p className="mt-1 text-xs text-slate-400">
              Server 3 Immutable Archive History · Status:{" "}
              <span className={fileStatus === "ACTIVE" ? "text-emerald-400" : "text-amber-400"}>
                {fileStatus}
              </span>
            </p>
          </div>
          <button
            onClick={onClose}
            className="rounded-lg p-1 text-slate-400 hover:bg-slate-800 hover:text-white"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {!isAdmin && (
          <div className="mx-6 mt-4 flex items-center gap-2 rounded-lg border border-slate-700 bg-slate-950/70 px-3 py-2 text-xs text-slate-300">
            <ShieldAlert className="h-4 w-4 shrink-0 text-amber-400" />
            <span>
              Read-only view: you can inspect all versions stored on Server 3, while only an{" "}
              <strong className="text-white">ADMIN</strong> can restore versions back to S1 & S2.
            </span>
          </div>
        )}

        {error && (
          <div className="mx-6 mt-4 rounded-lg border border-rose-500/40 bg-rose-950/50 px-3 py-2 text-xs text-rose-300">
            {error}
          </div>
        )}

        <div className="flex-1 overflow-y-auto p-6">
          {loading ? (
            <p className="font-mono text-xs text-slate-400">Loading Server 3 versions...</p>
          ) : versions.length === 0 ? (
            <p className="text-xs text-slate-400">No archived versions found.</p>
          ) : (
            <div className="space-y-3">
              {versions.map((v) => (
                <div
                  key={v.id}
                  className={`rounded-xl border p-4 ${
                    v.is_current
                      ? "border-emerald-500/40 bg-emerald-950/15"
                      : "border-slate-800 bg-slate-950/60"
                  }`}
                >
                  <div className="flex items-center justify-between">
                    <div className="flex items-center gap-2">
                      <span className="rounded bg-slate-800 px-2 py-0.5 font-mono text-xs font-bold text-white">
                        v{v.version_number}
                      </span>
                      {v.is_current && (
                        <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/20 px-2 py-0.5 font-mono text-[10px] font-semibold text-emerald-300">
                          <CheckCircle2 className="h-3 w-3" />
                          ACTIVE ON S1 & S2
                        </span>
                      )}
                    </div>
                    <span className="font-mono text-xs text-slate-300">
                      {formatBytes(v.size_bytes)}
                    </span>
                  </div>

                  <div className="mt-2.5 space-y-1 font-mono text-[11px] text-slate-400">
                    <div className="truncate" title={v.sha256_hash}>
                      SHA-256: <span className="text-slate-300">{v.sha256_hash}</span>
                    </div>
                    <div className="truncate" title={v.archive_path}>
                      S3 Blob: <span className="text-slate-300">{v.archive_path}</span>
                    </div>
                    <div>
                      Uploaded: {formatTimestamp(v.created_at)}
                      {v.uploader_email ? ` by ${v.uploader_email}` : ""}
                    </div>
                  </div>

                  {isAdmin && (
                    <div className="mt-3 flex items-center gap-2">
                      {!v.is_current && (
                        <button
                          onClick={() => handleRestore(v)}
                          disabled={restoringId !== null}
                          className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-600 px-3 py-1.5 text-xs font-semibold text-white transition hover:bg-emerald-500 disabled:opacity-50"
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          {restoringId === v.id ? "Restoring..." : "Restore to S1 & S2"}
                        </button>
                      )}
                      <button
                        onClick={() => handleDownloadVersion(v)}
                        className="inline-flex items-center gap-1.5 rounded-lg border border-slate-700 bg-slate-800 px-3 py-1.5 text-xs text-slate-200 transition hover:bg-slate-700"
                      >
                        <Download className="h-3.5 w-3.5" />
                        Download v{v.version_number}
                      </button>
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
