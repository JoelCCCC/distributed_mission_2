"use client";

import React, { useEffect, useState } from "react";
import Link from "next/link";
import { usePathname, useRouter } from "next/navigation";
import { HardDrive, LogOut, Shield, FolderTree, Activity } from "lucide-react";
import { useAuth } from "@/lib/auth";
import { api, HealthStatus } from "@/lib/api";

export function Navbar() {
  const { user, logout } = useAuth();
  const pathname = usePathname();
  const router = useRouter();
  const [health, setHealth] = useState<HealthStatus | null>(null);

  useEffect(() => {
    let active = true;
    const loadHealth = async () => {
      try {
        const res = await api.getHealth();
        if (active) setHealth(res);
      } catch {
        if (active) setHealth(null);
      }
    };
    loadHealth();
    const id = setInterval(loadHealth, 30000);
    return () => {
      active = false;
      clearInterval(id);
    };
  }, []);

  const handleLogout = () => {
    logout();
    router.replace("/login");
  };

  return (
    <header className="sticky top-0 z-30 border-b border-slate-800 bg-slate-950/90 backdrop-blur">
      <div className="mx-auto flex max-w-7xl items-center justify-between px-4 py-3 sm:px-6">
        <div className="flex items-center gap-6">
          <Link href="/dashboard" className="flex items-center gap-2.5">
            <div className="flex h-8 w-8 items-center justify-center rounded-lg bg-emerald-500/15 text-emerald-400 ring-1 ring-emerald-500/30">
              <HardDrive className="h-4 w-4" />
            </div>
            <span className="font-mono text-sm font-bold tracking-tight text-white">
              FileSync Vault
            </span>
          </Link>

          <nav className="flex items-center gap-1">
            <Link
              href="/dashboard"
              className={`flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition ${
                pathname === "/dashboard"
                  ? "bg-slate-800 text-white"
                  : "text-slate-400 hover:bg-slate-900 hover:text-slate-200"
              }`}
            >
              <FolderTree className="h-3.5 w-3.5" />
              Explorer
            </Link>
            {user?.role === "ADMIN" && (
              <Link
                href="/admin"
                className={`flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition ${
                  pathname === "/admin"
                    ? "bg-slate-800 text-white"
                    : "text-slate-400 hover:bg-slate-900 hover:text-slate-200"
                }`}
              >
                <Shield className="h-3.5 w-3.5" />
                Admin
              </Link>
            )}
          </nav>
        </div>

        <div className="flex items-center gap-3">
          {health && (
            <div
              title={`DB: ${health.database} | S1: ${health.storage.s1} | S2: ${health.storage.s2} | S3: ${health.storage.s3}`}
              className={`hidden items-center gap-1.5 rounded-full border px-2.5 py-1 font-mono text-[11px] sm:flex ${
                health.status === "ok"
                  ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-300"
                  : "border-amber-500/40 bg-amber-500/10 text-amber-300"
              }`}
            >
              <Activity className="h-3 w-3" />
              <span>S1·S2·S3 {health.status === "ok" ? "ONLINE" : "DEGRADED"}</span>
            </div>
          )}

          {user && (
            <div className="flex items-center gap-2 rounded-lg border border-slate-800 bg-slate-900 px-3 py-1.5 text-xs">
              <span className="font-mono text-slate-200">{user.email}</span>
              <span
                className={`rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold ${
                  user.role === "ADMIN"
                    ? "bg-purple-500/20 text-purple-300"
                    : "bg-sky-500/20 text-sky-300"
                }`}
              >
                {user.role}
              </span>
              {user.department_name && (
                <span className="hidden rounded bg-slate-800 px-1.5 py-0.5 font-mono text-[10px] text-slate-300 md:inline">
                  /{user.department_name}
                </span>
              )}
            </div>
          )}

          <button
            onClick={handleLogout}
            className="flex items-center gap-1.5 rounded-lg border border-slate-800 bg-slate-900 px-2.5 py-1.5 text-xs text-slate-300 transition hover:border-slate-700 hover:bg-slate-800 hover:text-white"
          >
            <LogOut className="h-3.5 w-3.5" />
            <span className="hidden sm:inline">Logout</span>
          </button>
        </div>
      </div>
    </header>
  );
}
