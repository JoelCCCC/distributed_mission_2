"use client";

import React, { useCallback, useEffect, useState } from "react";
import { RefreshCw, CheckCircle2, AlertTriangle, Loader2, Lock } from "lucide-react";
import { api, ApiError, formatTimestamp, SyncJob } from "@/lib/api";

interface SyncStatusBarProps {
  isAdmin: boolean;
  onSyncCompleted?: () => void;
}

export function SyncStatusBar({ isAdmin, onSyncCompleted }: SyncStatusBarProps) {
  const [latestJob, setLatestJob] = useState<SyncJob | null>(null);
  const [triggering, setTriggering] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [showErrorLog, setShowErrorLog] = useState(false);

  const fetchLatest = useCallback(async () => {
    try {
      const res = await api.listSyncJobs();
      if (res.jobs.length > 0) {
        setLatestJob(res.jobs[0]);
      }
    } catch {
      // ignore initial fetch error
    }
  }, []);

  useEffect(() => {
    fetchLatest();
  }, [fetchLatest]);

  useEffect(() => {
    if (!latestJob || latestJob.status !== "RUNNING") return;

    const timer = setInterval(async () => {
      try {
        const updated = await api.getSyncJob(latestJob.id);
        setLatestJob(updated);
        if (updated.status !== "RUNNING") {
          onSyncCompleted?.();
        }
      } catch {
        // ignore transient polling error
      }
    }, 1000);

    return () => clearInterval(timer);
  }, [latestJob, onSyncCompleted]);

  const handleTriggerSync = async () => {
    if (!isAdmin) return;
    setError(null);
    setTriggering(true);
    try {
      const res = await api.triggerSync();
      const job = await api.getSyncJob(res.job_id);
      setLatestJob(job);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to start sync");
    } finally {
      setTriggering(false);
    }
  };

  const isRunning = latestJob?.status === "RUNNING";

  return (
    <div className="rounded-xl border border-slate-800 bg-slate-900/70 p-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex items-start gap-3">
          <div className="mt-0.5">
            {isRunning ? (
              <Loader2 className="h-5 w-5 animate-spin text-sky-400" />
            ) : latestJob?.status === "FAILED" ? (
              <AlertTriangle className="h-5 w-5 text-amber-400" />
            ) : (
              <CheckCircle2 className="h-5 w-5 text-emerald-400" />
            )}
          </div>
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-sm font-semibold text-white">
                Cluster Reconciliation (S1 · S2 · S3)
              </h2>
              {latestJob && (
                <span
                  className={`rounded-full px-2 py-0.5 font-mono text-[10px] font-semibold ${
                    latestJob.status === "RUNNING"
                      ? "bg-sky-500/20 text-sky-300"
                      : latestJob.status === "COMPLETED"
                      ? "bg-emerald-500/20 text-emerald-300"
                      : "bg-rose-500/20 text-rose-300"
                  }`}
                >
                  {latestJob.status}
                </span>
              )}
            </div>

            {latestJob ? (
              <p className="mt-1 font-mono text-xs text-slate-400">
                Checked: <span className="text-slate-200">{latestJob.files_checked}</span>{" "}
                · Repaired: <span className="text-emerald-300">{latestJob.files_repaired}</span>{" "}
                · Started: {formatTimestamp(latestJob.started_at)}
                {latestJob.finished_at && ` · Finished: ${formatTimestamp(latestJob.finished_at)}`}
              </p>
            ) : (
              <p className="mt-1 text-xs text-slate-400">
                No sync jobs recorded yet. Reconciliation verifies S1/S2 active mirrors and S3 archive blobs.
              </p>
            )}

            {latestJob?.error_log && (
              <button
                onClick={() => setShowErrorLog((v) => !v)}
                className="mt-1 text-xs text-amber-300 underline hover:text-amber-200"
              >
                {showErrorLog ? "Hide sync error log" : "View sync error log"}
              </button>
            )}
          </div>
        </div>

        <div className="flex items-center gap-2">
          {isAdmin ? (
            <button
              onClick={handleTriggerSync}
              disabled={triggering || isRunning}
              className="flex items-center gap-2 rounded-lg bg-emerald-600 px-4 py-2 text-xs font-semibold text-white shadow transition hover:bg-emerald-500 disabled:cursor-not-allowed disabled:opacity-50"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${isRunning || triggering ? "animate-spin" : ""}`} />
              {isRunning ? "Syncing Servers..." : "Sync All Servers"}
            </button>
          ) : (
            <span className="flex items-center gap-1.5 rounded-lg border border-slate-800 bg-slate-950 px-3 py-2 text-xs text-slate-400">
              <Lock className="h-3.5 w-3.5" />
              Admin only to trigger sync
            </span>
          )}
        </div>
      </div>

      {error && (
        <div className="mt-3 rounded-lg border border-rose-500/40 bg-rose-950/50 px-3 py-2 text-xs text-rose-300">
          {error}
        </div>
      )}

      {showErrorLog && latestJob?.error_log && (
        <pre className="mt-3 max-h-40 overflow-auto rounded-lg border border-amber-500/30 bg-slate-950 p-3 font-mono text-xs text-amber-200">
          {latestJob.error_log}
        </pre>
      )}
    </div>
  );
}
