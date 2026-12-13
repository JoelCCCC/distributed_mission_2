"use client";

import React, { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { Building2, UserPlus, Users, Shield, CheckCircle2, AlertCircle } from "lucide-react";
import { useAuth } from "@/lib/auth";
import { api, ApiError, Department, formatTimestamp, User } from "@/lib/api";
import { Navbar } from "@/components/Navbar";

export default function AdminPage() {
  const { user, loading: authLoading } = useAuth();
  const router = useRouter();

  const [departments, setDepartments] = useState<Department[]>([]);
  const [users, setUsers] = useState<User[]>([]);
  const [loading, setLoading] = useState(true);

  const [deptName, setDeptName] = useState("");
  const [creatingDept, setCreatingDept] = useState(false);

  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState<"USER" | "ADMIN">("USER");
  const [selectedDeptId, setSelectedDeptId] = useState("");
  const [creatingUser, setCreatingUser] = useState(false);

  const [toast, setToast] = useState<{ type: "ok" | "err"; text: string } | null>(null);

  useEffect(() => {
    if (!authLoading) {
      if (!user) {
        router.replace("/login");
      } else if (user.role !== "ADMIN") {
        router.replace("/dashboard");
      }
    }
  }, [user, authLoading, router]);

  const showToast = (type: "ok" | "err", text: string) => {
    setToast({ type, text });
    setTimeout(() => setToast((prev) => (prev?.text === text ? null : prev)), 5000);
  };

  const loadData = useCallback(async () => {
    setLoading(true);
    try {
      const [deptRes, userRes] = await Promise.all([api.listDepartments(), api.listUsers()]);
      setDepartments(deptRes.departments);
      setUsers(userRes.users);
      if (deptRes.departments.length > 0 && !selectedDeptId) {
        setSelectedDeptId(deptRes.departments[0].id);
      }
    } catch (err) {
      showToast("err", err instanceof ApiError ? err.message : "Failed to load admin data");
    } finally {
      setLoading(false);
    }
  }, [selectedDeptId]);

  useEffect(() => {
    if (user?.role === "ADMIN") {
      loadData();
    }
  }, [user, loadData]);

  const handleCreateDepartment = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreatingDept(true);
    try {
      const res = await api.createDepartment(deptName.trim());
      setDeptName("");
      showToast(
        "ok",
        `Created department "/${res.department.name}" and provisioned directories on S1 & S2`
      );
      await loadData();
    } catch (err) {
      showToast("err", err instanceof ApiError ? err.message : "Failed to create department");
    } finally {
      setCreatingDept(false);
    }
  };

  const handleCreateUser = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreatingUser(true);
    try {
      const res = await api.createUser({
        email: email.trim(),
        password,
        role,
        department_id: role === "USER" ? selectedDeptId || null : null,
      });
      setEmail("");
      setPassword("");
      showToast("ok", `Created ${res.user.role} account for ${res.user.email}`);
      await loadData();
    } catch (err) {
      showToast("err", err instanceof ApiError ? err.message : "Failed to create user");
    } finally {
      setCreatingUser(false);
    }
  };

  if (authLoading || !user || user.role !== "ADMIN") {
    return (
      <div className="flex min-h-screen items-center justify-center font-mono text-sm text-slate-400">
        Verifying admin access...
      </div>
    );
  }

  return (
    <div className="min-h-screen bg-[#0b0f17]">
      <Navbar />

      <main className="mx-auto max-w-7xl space-y-6 px-4 py-6 sm:px-6">
        <div className="flex items-center gap-3">
          <div className="flex h-10 w-10 items-center justify-center rounded-lg bg-purple-500/15 text-purple-400 ring-1 ring-purple-500/30">
            <Shield className="h-5 w-5" />
          </div>
          <div>
            <h1 className="text-lg font-bold text-white">Administration</h1>
            <p className="text-xs text-slate-400">
              Manage departments (root directories on S1 & S2) and department-scoped user accounts
            </p>
          </div>
        </div>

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

        <div className="grid gap-6 lg:grid-cols-2">
          {/* Departments Panel */}
          <section className="rounded-xl border border-slate-800 bg-slate-900/70 p-6">
            <div className="mb-4 flex items-center gap-2">
              <Building2 className="h-4 w-4 text-sky-400" />
              <h2 className="text-sm font-semibold text-white">Departments</h2>
            </div>

            <form onSubmit={handleCreateDepartment} className="mb-5 flex gap-2">
              <input
                type="text"
                required
                value={deptName}
                onChange={(e) => setDeptName(e.target.value)}
                placeholder="e.g. engineering"
                className="flex-1 rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 font-mono text-xs text-white placeholder-slate-500 focus:border-emerald-500 focus:outline-none"
              />
              <button
                type="submit"
                disabled={creatingDept || !deptName.trim()}
                className="rounded-lg bg-emerald-600 px-4 py-2 text-xs font-semibold text-white transition hover:bg-emerald-500 disabled:opacity-50"
              >
                {creatingDept ? "Creating..." : "Create"}
              </button>
            </form>

            <div className="divide-y divide-slate-800/80 rounded-lg border border-slate-800 bg-slate-950/50">
              {loading ? (
                <p className="p-4 font-mono text-xs text-slate-400">Loading departments...</p>
              ) : departments.length === 0 ? (
                <p className="p-4 text-xs text-slate-400">No departments created yet.</p>
              ) : (
                departments.map((d) => (
                  <div key={d.id} className="flex items-center justify-between px-4 py-3 text-xs">
                    <div>
                      <p className="font-mono font-semibold text-white">/{d.name}</p>
                      <p className="font-mono text-[11px] text-slate-500">ID: {d.id}</p>
                    </div>
                    <span className="font-mono text-[11px] text-slate-400">
                      {formatTimestamp(d.created_at)}
                    </span>
                  </div>
                ))
              )}
            </div>
          </section>

          {/* Users Panel */}
          <section className="rounded-xl border border-slate-800 bg-slate-900/70 p-6">
            <div className="mb-4 flex items-center gap-2">
              <UserPlus className="h-4 w-4 text-emerald-400" />
              <h2 className="text-sm font-semibold text-white">Create User</h2>
            </div>

            <form onSubmit={handleCreateUser} className="space-y-3">
              <div className="grid gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-[11px] text-slate-400">Email</label>
                  <input
                    type="email"
                    required
                    value={email}
                    onChange={(e) => setEmail(e.target.value)}
                    placeholder="user@company.com"
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-white placeholder-slate-500 focus:border-emerald-500 focus:outline-none"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-[11px] text-slate-400">
                    Password (min 6 chars)
                  </label>
                  <input
                    type="password"
                    required
                    minLength={6}
                    value={password}
                    onChange={(e) => setPassword(e.target.value)}
                    placeholder="••••••••"
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-white placeholder-slate-500 focus:border-emerald-500 focus:outline-none"
                  />
                </div>
              </div>

              <div className="grid gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-[11px] text-slate-400">Role</label>
                  <select
                    value={role}
                    onChange={(e) => setRole(e.target.value as "USER" | "ADMIN")}
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-white focus:border-emerald-500 focus:outline-none"
                  >
                    <option value="USER">USER (Department Scoped)</option>
                    <option value="ADMIN">ADMIN (Full Access)</option>
                  </select>
                </div>

                <div>
                  <label className="mb-1 block text-[11px] text-slate-400">Department</label>
                  <select
                    value={selectedDeptId}
                    onChange={(e) => setSelectedDeptId(e.target.value)}
                    disabled={role === "ADMIN"}
                    required={role === "USER"}
                    className="w-full rounded-lg border border-slate-700 bg-slate-950 px-3 py-2 text-xs text-white focus:border-emerald-500 focus:outline-none disabled:opacity-40"
                  >
                    {role === "ADMIN" ? (
                      <option value="">All Departments (Global)</option>
                    ) : departments.length === 0 ? (
                      <option value="">Create a department first</option>
                    ) : (
                      departments.map((d) => (
                        <option key={d.id} value={d.id}>
                          /{d.name}
                        </option>
                      ))
                    )}
                  </select>
                </div>
              </div>

              <button
                type="submit"
                disabled={creatingUser || (role === "USER" && !selectedDeptId)}
                className="w-full rounded-lg bg-sky-600 px-4 py-2 text-xs font-semibold text-white transition hover:bg-sky-500 disabled:opacity-50"
              >
                {creatingUser ? "Creating User..." : "Create User Account"}
              </button>
            </form>
          </section>
        </div>

        {/* Users Table */}
        <section className="overflow-hidden rounded-xl border border-slate-800 bg-slate-900/70">
          <div className="flex items-center gap-2 border-b border-slate-800 px-6 py-4">
            <Users className="h-4 w-4 text-slate-400" />
            <h2 className="text-sm font-semibold text-white">All Users ({users.length})</h2>
          </div>

          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-slate-800 bg-slate-950/50 font-mono text-[11px] uppercase text-slate-400">
                <tr>
                  <th className="px-6 py-2.5">Email</th>
                  <th className="px-6 py-2.5">Role</th>
                  <th className="px-6 py-2.5">Department</th>
                  <th className="px-6 py-2.5">Created</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-800/70">
                {users.map((u) => (
                  <tr key={u.id} className="hover:bg-slate-800/30">
                    <td className="px-6 py-3 font-mono text-white">{u.email}</td>
                    <td className="px-6 py-3">
                      <span
                        className={`rounded px-1.5 py-0.5 font-mono text-[10px] font-semibold ${
                          u.role === "ADMIN"
                            ? "bg-purple-500/20 text-purple-300"
                            : "bg-sky-500/20 text-sky-300"
                        }`}
                      >
                        {u.role}
                      </span>
                    </td>
                    <td className="px-6 py-3 font-mono text-slate-300">
                      {u.department_name ? `/${u.department_name}` : "All (Global)"}
                    </td>
                    <td className="px-6 py-3 font-mono text-slate-400">
                      {formatTimestamp(u.created_at)}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      </main>
    </div>
  );
}
