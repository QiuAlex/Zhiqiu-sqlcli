// Client helpers for saved MySQL/Redis connections.
// Profiles and passwords live only in the server-side encrypted cache file.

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
