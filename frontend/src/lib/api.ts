export const API_BASE_URL =
  process.env.NEXT_PUBLIC_API_URL?.replace(/\/$/, "") || "http://localhost:8080";

const TOKEN_STORAGE_KEY = "filesync_jwt";

export function getStoredToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem(TOKEN_STORAGE_KEY);
}

export function setStoredToken(token: string | null) {
  if (typeof window === "undefined") return;
  if (token) {
    localStorage.setItem(TOKEN_STORAGE_KEY, token);
  } else {
    localStorage.removeItem(TOKEN_STORAGE_KEY);
  }
}

export interface User {
  id: string;
  email: string;
  role: "ADMIN" | "USER";
  department_id: string | null;
  department_name?: string | null;
  created_at: string;
}

export interface Department {
  id: string;
  name: string;
  root_folder_id?: string | null;
  created_at: string;
}

export interface Breadcrumb {
  id: string;
  name: string;
}

export interface Folder {
  id: string;
  name: string;
  parent_id: string | null;
  department_id: string;
  created_by: string | null;
  created_at: string;
}

export interface FileItem {
  id: string;
  folder_id: string;
  name: string;
  status: "ACTIVE" | "ARCHIVED";
  current_version_id: string | null;
  version_number: number;
  version_count: number;
  sha256_hash: string;
  size_bytes: number;
  created_at: string;
  updated_at: string;
}

export interface FileVersion {
  id: string;
  file_id: string;
  version_number: number;
  sha256_hash: string;
  size_bytes: number;
  archive_path: string;
  uploaded_by: string | null;
  uploader_email?: string | null;
  is_current: boolean;
  created_at: string;
}

export interface ConflictFileInfo {
  id: string;
  name: string;
  status: "ACTIVE" | "ARCHIVED";
  current_version_number: number;
  next_version_number: number;
  size_bytes: number;
  updated_at: string;
}

export interface ConflictCheckResponse {
  exists: boolean;
  file?: ConflictFileInfo;
}

export interface FolderListingResponse {
  current_folder: Folder | null;
  breadcrumbs: Breadcrumb[];
  folders: Folder[];
  files: FileItem[];
}

export interface SyncJob {
  id: string;
  triggered_by: string | null;
  triggered_by_email?: string | null;
  status: "RUNNING" | "COMPLETED" | "FAILED";
  files_checked: number;
  files_repaired: number;
  error_log: string | null;
  started_at: string;
  finished_at: string | null;
}

export interface HealthStatus {
  status: "ok" | "degraded";
  database: string;
  storage: {
    s1: string;
    s2: string;
    s3: string;
  };
}

export class ApiError extends Error {
  status: number;
  payload?: unknown;

  constructor(status: number, message: string, payload?: unknown) {
    super(message);
    this.status = status;
    this.payload = payload;
  }
}

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const token = getStoredToken();
  const headers = new Headers(init.headers);
  if (token) {
    headers.set("Authorization", `Bearer ${token}`);
  }
  if (init.body && !(init.body instanceof FormData) && !headers.has("Content-Type")) {
    headers.set("Content-Type", "application/json");
  }

  const res = await fetch(`${API_BASE_URL}${path}`, {
    ...init,
    headers,
  });

  const text = await res.text();
  let data: unknown = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }

  if (!res.ok) {
    const errMsg =
      typeof data === "object" && data !== null && "error" in data
        ? String((data as { error: unknown }).error)
        : `Request failed with status ${res.status}`;
    throw new ApiError(res.status, errMsg, data);
  }

  return data as T;
}

export const api = {
  getHealth: () =>
    fetch(`${API_BASE_URL}/api/health`).then((r) => r.json() as Promise<HealthStatus>),

  login: (email: string, password: string) =>
    request<{ token: string; user: User }>("/api/auth/login", {
      method: "POST",
      body: JSON.stringify({ email, password }),
    }),

  me: () => request<{ user: User }>("/api/auth/me"),

  listDepartments: () => request<{ departments: Department[] }>("/api/admin/departments"),

  createDepartment: (name: string) =>
    request<{ department: Department }>("/api/admin/departments", {
      method: "POST",
      body: JSON.stringify({ name }),
    }),

  listUsers: () => request<{ users: User[] }>("/api/admin/users"),

  createUser: (payload: {
    email: string;
    password: string;
    role: "ADMIN" | "USER";
    department_id: string | null;
  }) =>
    request<{ user: User }>("/api/admin/users", {
      method: "POST",
      body: JSON.stringify(payload),
    }),

  listFolders: (parentId?: string | null, includeArchived = false) => {
    const params = new URLSearchParams();
    if (parentId) params.set("parent_id", parentId);
    if (includeArchived) params.set("include_archived", "true");
    const qs = params.toString();
    return request<FolderListingResponse>(`/api/folders${qs ? `?${qs}` : ""}`);
  },

  createFolder: (name: string, parentId: string) =>
    request<{ folder: Folder }>("/api/folders", {
      method: "POST",
      body: JSON.stringify({ name, parent_id: parentId }),
    }),

  checkFileConflict: (folderId: string, name: string) => {
    const params = new URLSearchParams({ folder_id: folderId, name });
    return request<ConflictCheckResponse>(`/api/files/check?${params.toString()}`);
  },

  uploadFile: (
    folderId: string,
    file: File,
    conflictMode: "create" | "overwrite" | "new_version",
    onProgress?: (percent: number) => void
  ): Promise<{ file: FileItem; conflict_mode: string; s3_deduplicated: boolean }> => {
    return new Promise((resolve, reject) => {
      const xhr = new XMLHttpRequest();
      xhr.open("POST", `${API_BASE_URL}/api/files/upload`);

      const token = getStoredToken();
      if (token) {
        xhr.setRequestHeader("Authorization", `Bearer ${token}`);
      }

      xhr.upload.onprogress = (ev) => {
        if (ev.lengthComputable && onProgress) {
          onProgress(Math.round((ev.loaded / ev.total) * 100));
        }
      };

      xhr.onload = () => {
        let parsed: unknown = null;
        try {
          parsed = JSON.parse(xhr.responseText);
        } catch {
          parsed = null;
        }
        if (xhr.status >= 200 && xhr.status < 300) {
          resolve(parsed as { file: FileItem; conflict_mode: string; s3_deduplicated: boolean });
        } else {
          const msg =
            typeof parsed === "object" && parsed !== null && "error" in parsed
              ? String((parsed as { error: unknown }).error)
              : `Upload failed (${xhr.status})`;
          reject(new ApiError(xhr.status, msg, parsed));
        }
      };

      xhr.onerror = () => reject(new ApiError(0, "Network error during upload"));

      const form = new FormData();
      form.append("folder_id", folderId);
      form.append("conflict_mode", conflictMode);
      form.append("file", file);
      xhr.send(form);
    });
  },

  downloadFile: async (fileId: string, fileName: string, versionId?: string) => {
    const token = getStoredToken();
    const qs = versionId ? `?version_id=${encodeURIComponent(versionId)}` : "";
    const res = await fetch(`${API_BASE_URL}/api/files/${fileId}/download${qs}`, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (!res.ok) {
      let msg = `Download failed (${res.status})`;
      try {
        const err = await res.json();
        if (err?.error) msg = err.error;
      } catch {
        // ignore
      }
      throw new ApiError(res.status, msg);
    }
    const servedBy = res.headers.get("X-Served-By") || "storage";
    const blob = await res.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = fileName;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
    return servedBy;
  },

  deleteFile: (fileId: string) =>
    request<{ id: string; status: string; message: string }>(`/api/files/${fileId}`, {
      method: "DELETE",
    }),

  listVersions: (fileId: string) =>
    request<{ file_id: string; name: string; status: "ACTIVE" | "ARCHIVED"; versions: FileVersion[] }>(
      `/api/files/${fileId}/versions`
    ),

  restoreVersion: (fileId: string, versionId: string) =>
    request<{ file_id: string; version_id: string; version_number: number; status: string; message: string }>(
      `/api/files/${fileId}/restore/${versionId}`,
      { method: "POST" }
    ),

  triggerSync: () =>
    request<{ job_id: string; status: string }>("/api/sync", { method: "POST" }),

  getSyncJob: (jobId: string) => request<SyncJob>(`/api/sync/${jobId}`),

  listSyncJobs: () => request<{ jobs: SyncJob[] }>("/api/sync"),
};

export function formatBytes(bytes: number): string {
  if (bytes === 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / Math.pow(1024, i);
  return `${val >= 10 || i === 0 ? val.toFixed(0) : val.toFixed(1)} ${units[i]}`;
}

export function formatTimestamp(iso: string): string {
  try {
    const d = new Date(iso);
    return d.toLocaleString(undefined, {
      year: "numeric",
      month: "short",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    });
  } catch {
    return iso;
  }
}
