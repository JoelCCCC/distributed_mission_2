"use client";

import React, { useRef, useState } from "react";
import { Upload, X, AlertTriangle, FileCheck2, Layers, RefreshCw } from "lucide-react";
import { api, ApiError, ConflictFileInfo, formatBytes } from "@/lib/api";

interface UploadModalProps {
  folderId: string;
  folderPathLabel: string;
  onClose: () => void;
  onUploaded: (message: string) => void;
}

export function UploadModal({
  folderId,
  folderPathLabel,
  onClose,
  onUploaded,
}: UploadModalProps) {
  const inputRef = useRef<HTMLInputElement>(null);
  const [selectedFile, setSelectedFile] = useState<File | null>(null);
  const [checking, setChecking] = useState(false);
  const [conflict, setConflict] = useState<ConflictFileInfo | null>(null);
  const [conflictMode, setConflictMode] = useState<"new_version" | "overwrite">("new_version");
  const [uploading, setUploading] = useState(false);
  const [progress, setProgress] = useState(0);
  const [error, setError] = useState<string | null>(null);

  const handleSelectFile = async (file: File | null) => {
    setError(null);
    setConflict(null);
    setSelectedFile(file);
    if (!file) return;

    setChecking(true);
    try {
      const checkRes = await api.checkFileConflict(folderId, file.name);
      if (checkRes.exists && checkRes.file) {
        setConflict(checkRes.file);
        setConflictMode("new_version");
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to check existing file");
    } finally {
      setChecking(false);
    }
  };

  const handleDrop = (e: React.DragEvent) => {
    e.preventDefault();
    const file = e.dataTransfer.files?.[0] || null;
    handleSelectFile(file);
  };

  const handleUpload = async () => {
    if (!selectedFile) return;
    setError(null);
    setUploading(true);
    setProgress(0);

    const mode = conflict ? conflictMode : "create";
    try {
      const res = await api.uploadFile(folderId, selectedFile, mode, (pct) => setProgress(pct));
      const dedupNote = res.s3_deduplicated ? " (S3 deduplicated)" : "";
      const modeLabel =
        mode === "overwrite"
          ? `overwrote v${res.file.version_number}`
          : `saved as v${res.file.version_number}`;
      onUploaded(`Uploaded ${res.file.name} — ${modeLabel}${dedupNote}`);
      onClose();
    } catch (err) {
      if (err instanceof ApiError && err.status === 409) {
        const payload = err.payload as { conflict?: ConflictFileInfo } | undefined;
        if (payload?.conflict) {
          setConflict(payload.conflict);
          setConflictMode("new_version");
          setError("A file with this name already exists. Please choose how to proceed.");
          setUploading(false);
          return;
        }
      }
      setError(err instanceof ApiError ? err.message : "Upload failed");
    } finally {
      setUploading(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-4 backdrop-blur-sm">
      <div className="w-full max-w-lg rounded-xl border border-slate-800 bg-slate-900 p-6 shadow-2xl">
        <div className="mb-4 flex items-center justify-between">
          <div>
            <h3 className="text-base font-semibold text-white">Upload File</h3>
            <p className="font-mono text-xs text-slate-400">Target: {folderPathLabel}</p>
          </div>
          <button
            onClick={onClose}
            disabled={uploading}
            className="rounded-lg p-1 text-slate-400 hover:bg-slate-800 hover:text-white"
          >
            <X className="h-5 w-5" />
          </button>
        </div>

        {/* Dropzone */}
        <div
          onDragOver={(e) => e.preventDefault()}
          onDrop={handleDrop}
          onClick={() => !uploading && inputRef.current?.click()}
          className="flex cursor-pointer flex-col items-center justify-center rounded-xl border-2 border-dashed border-slate-700 bg-slate-950/70 px-6 py-8 text-center transition hover:border-sky-500/60"
        >
          <input
            ref={inputRef}
            type="file"
            className="hidden"
            onChange={(e) => handleSelectFile(e.target.files?.[0] || null)}
          />
          {selectedFile ? (
            <>
              <FileCheck2 className="mb-2 h-8 w-8 text-emerald-400" />
              <p className="font-mono text-sm font-medium text-white">{selectedFile.name}</p>
              <p className="mt-1 font-mono text-xs text-slate-400">
                {formatBytes(selectedFile.size)} · Click to choose another file
              </p>
            </>
          ) : (
            <>
              <Upload className="mb-2 h-8 w-8 text-slate-400" />
              <p className="text-sm text-slate-200">Drag & drop a file here, or click to browse</p>
              <p className="mt-1 text-xs text-slate-500">
                Streamed with SHA-256 hashing → replicated to S1, S2 & deduplicated on S3
              </p>
            </>
          )}
        </div>

        {checking && (
          <p className="mt-3 font-mono text-xs text-sky-400">
            Checking folder for existing file name...
          </p>
        )}

        {/* Conflict Resolution Prompt */}
        {conflict && !checking && (
          <div className="mt-4 rounded-xl border border-amber-500/40 bg-amber-950/30 p-4">
            <div className="flex items-start gap-2.5">
              <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-400" />
              <div className="text-xs">
                <p className="font-semibold text-amber-200">
                  &ldquo;{conflict.name}&rdquo; already exists in this folder
                </p>
                <p className="mt-0.5 font-mono text-amber-300/80">
                  Current: v{conflict.current_version_number} ({conflict.status}) ·{" "}
                  {formatBytes(conflict.size_bytes)}
                </p>
              </div>
            </div>

            <div className="mt-3 space-y-2">
              <label
                className={`flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 transition ${
                  conflictMode === "new_version"
                    ? "border-sky-500 bg-sky-500/10"
                    : "border-slate-700 bg-slate-950/50 hover:border-slate-600"
                }`}
              >
                <input
                  type="radio"
                  name="conflictMode"
                  value="new_version"
                  checked={conflictMode === "new_version"}
                  onChange={() => setConflictMode("new_version")}
                  className="mt-0.5"
                />
                <div>
                  <div className="flex items-center gap-1.5 text-xs font-semibold text-white">
                    <Layers className="h-3.5 w-3.5 text-sky-400" />
                    Save as New Version (v{conflict.next_version_number})
                  </div>
                  <p className="mt-0.5 text-[11px] text-slate-400">
                    Keeps v1..v{conflict.current_version_number} intact in Server 3 version history
                    and promotes v{conflict.next_version_number} to S1 & S2.
                  </p>
                </div>
              </label>

              <label
                className={`flex cursor-pointer items-start gap-2.5 rounded-lg border p-3 transition ${
                  conflictMode === "overwrite"
                    ? "border-amber-500 bg-amber-500/10"
                    : "border-slate-700 bg-slate-950/50 hover:border-slate-600"
                }`}
              >
                <input
                  type="radio"
                  name="conflictMode"
                  value="overwrite"
                  checked={conflictMode === "overwrite"}
                  onChange={() => setConflictMode("overwrite")}
                  className="mt-0.5"
                />
                <div>
                  <div className="flex items-center gap-1.5 text-xs font-semibold text-white">
                    <RefreshCw className="h-3.5 w-3.5 text-amber-400" />
                    Overwrite Current File (replace v{conflict.current_version_number})
                  </div>
                  <p className="mt-0.5 text-[11px] text-slate-400">
                    Replaces the active file on S1 & S2 and updates v{conflict.current_version_number}{" "}
                    in place without adding a new version entry.
                  </p>
                </div>
              </label>
            </div>
          </div>
        )}

        {/* Upload progress */}
        {uploading && (
          <div className="mt-4">
            <div className="mb-1 flex justify-between font-mono text-xs text-slate-300">
              <span>Uploading & replicating to S1, S2, S3...</span>
              <span>{progress}%</span>
            </div>
            <div className="h-2 overflow-hidden rounded-full bg-slate-800">
              <div
                className="h-full bg-emerald-500 transition-all"
                style={{ width: `${progress}%` }}
              />
            </div>
          </div>
        )}

        {error && (
          <div className="mt-3 rounded-lg border border-rose-500/40 bg-rose-950/50 px-3 py-2 text-xs text-rose-300">
            {error}
          </div>
        )}

        <div className="mt-5 flex justify-end gap-2">
          <button
            onClick={onClose}
            disabled={uploading}
            className="rounded-lg border border-slate-700 bg-slate-800 px-4 py-2 text-xs font-medium text-slate-300 hover:bg-slate-700"
          >
            Cancel
          </button>
          <button
            onClick={handleUpload}
            disabled={!selectedFile || checking || uploading}
            className="rounded-lg bg-emerald-600 px-4 py-2 text-xs font-semibold text-white transition hover:bg-emerald-500 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {uploading
              ? "Replicating..."
              : conflict
              ? conflictMode === "new_version"
                ? `Upload as v${conflict.next_version_number}`
                : "Overwrite File"
              : "Upload File"}
          </button>
        </div>
      </div>
    </div>
  );
}
