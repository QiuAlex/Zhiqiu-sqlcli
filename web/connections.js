// Client helpers for saved MySQL connections.
// Profiles and passwords live only in the server-side encrypted cache file;
// browser localStorage is used only as a one-time migration source.

const LEGACY_STORAGE_KEY = "sqlclient.connections.v1";

export async function listConnections(apiFetch) {
  const data = await apiFetch("/api/connections");
  return data && Array.isArray(data.connections) ? data.connections : [];
}

export async function saveConnection(apiFetch, form) {
  return apiFetch("/api/connections", { method: "POST", json: form });
}

export async function removeConnection(apiFetch, id) {
  await apiFetch(`/api/connections/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export async function loadConnectionPassword(apiFetch, id) {
  const data = await apiFetch(`/api/connections/${encodeURIComponent(id)}/password`);
  return data && typeof data.password === "string" ? data.password : "";
}

// migrateLegacyConnections uploads profiles saved in localStorage by older
// versions to the encrypted server-side cache, then removes the localStorage
// copy so plaintext passwords do not remain in browser storage.
export async function migrateLegacyConnections(apiFetch) {
  let raw = null;
  try {
    raw = localStorage.getItem(LEGACY_STORAGE_KEY);
  } catch {
    return 0;
  }
  if (!raw) return 0;

  let list = [];
  try {
    const parsed = JSON.parse(raw);
    list = Array.isArray(parsed)
      ? parsed
      : parsed && Array.isArray(parsed.profiles)
        ? parsed.profiles
        : [];
  } catch {
    list = [];
  }

  let migrated = 0;
  for (const item of list) {
    if (!item || typeof item !== "object") continue;
    const savePassword = Boolean(item.savePassword);
    const port = Number(item.port);
    try {
      await saveConnection(apiFetch, {
        host: typeof item.host === "string" ? item.host : "",
        port: Number.isFinite(port) && port > 0 ? Math.trunc(port) : 3306,
        user: typeof item.user === "string" ? item.user : "",
        password: savePassword && typeof item.password === "string" ? item.password : "",
        database: typeof item.database === "string" ? item.database : "",
        tls: typeof item.tls === "string" ? item.tls : "preferred",
        savePassword,
      });
      migrated += 1;
    } catch {
      // Keep trying the remaining profiles; the legacy plaintext copy is
      // removed below regardless.
    }
  }
  try {
    localStorage.removeItem(LEGACY_STORAGE_KEY);
  } catch {
    // Storage may be unavailable; migration has already been attempted.
  }
  return migrated;
}
