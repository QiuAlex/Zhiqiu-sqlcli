// sqlclient frontend: a dependency-free ES module driving the JSON API.
import { createSqlSuggester } from "./suggest.js";
import {
  listConnections,
  loadConnectionPassword,
  removeConnection,
  saveConnection,
} from "./connections.js";

const CONNECT_TIMEOUT_MS = 15000;
const STORAGE_HISTORY_KEY = "sqlclient.history.v1";
const STORAGE_UI_KEY = "sqlclient.ui.layout.v1";
const MAX_HISTORY = 50;
const SQL_PREVIEW_LIMIT = 180;

const $ = (id) => document.getElementById(id);

const ui = {
  layout: $("layout"),
  toggleSidebarBtn: $("toggle-sidebar-btn"),
  workspace: $("workspace"),
  resultResizer: $("result-resizer"),
  resultSection: $("result-section"),
  serverInfo: $("server-info"),
  newConnBtn: $("new-conn-btn"),
  connectModal: $("connect-modal"),
  closeConnectModalBtn: $("close-connect-modal-btn"),
  connectForm: $("connect-form"),
  connectBtn: $("connect-btn"),
  connectError: $("connect-error"),
  kind: $("conn-kind"),
  host: $("conn-host"),
  port: $("conn-port"),
  user: $("conn-user"),
  userLabel: $("conn-user-label"),
  databaseLabel: $("conn-database-label"),
  tlsPreferred: $("conn-tls-preferred"),
  keyFilterRow: $("key-filter-row"),
  keyFilter: $("key-filter"),
  password: $("conn-password"),
  database: $("conn-database"),
  tls: $("conn-tls"),
  togglePasswordBtn: $("toggle-password-btn"),
  rememberPassword: $("conn-remember-password"),
  profileSelect: $("saved-conn-select"),
  deleteProfileBtn: $("delete-conn-btn"),
  disconnectBtn: $("disconnect-btn"),
  refreshDbsBtn: $("refresh-dbs-btn"),
  selectDbsBtn: $("select-dbs-btn"),
  dbSelectModal: $("db-select-modal"),
  closeDbModalBtn: $("close-db-modal-btn"),
  dbSelectList: $("db-select-list"),
  dbTree: $("db-tree"),
  queryDb: $("query-db"),
  queryDbLabel: $("query-db-label"),
  runBtn: $("run-btn"),
  cancelBtn: $("cancel-btn"),
  status: $("status-text"),
  editor: $("sql-editor"),
  mirror: $("sql-mirror"),
  suggest: $("sql-suggest"),
  tabs: Array.from(document.querySelectorAll(".tab")),
  panes: {
    result: $("pane-result"),
    message: $("pane-message"),
    history: $("pane-history"),
  },
  copyBtn: $("copy-btn"),
  downloadBtn: $("download-btn"),
  messageContent: $("message-content"),
  historyList: $("history-list"),
  historyCount: $("history-count"),
  clearHistoryBtn: $("clear-history-btn"),
};

const state = {
  sessionId: null,
  kind: "",
  formKind: "mysql",
  serverVersion: "",
  defaultDatabase: "",
  connectionTarget: null,
  databases: [],
  selectedDbs: new Set(),
  busy: false,
  connecting: false,
  abortController: null,
  lastResult: null,
  history: [],
  activeTab: "result",
  tableCache: new Map(),
  tablePromises: new Map(),
  columnCache: new Map(),
  columnPromises: new Map(),
  connections: [],
  selectedProfileId: "",
  loadingProfilePassword: false,
  sidebarCollapsed: false,
  resultRatio: 0.42,
};

let suggestions = null;

// ---------- Small DOM helpers ----------

function make(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

function makeHint(text, isError = false) {
  return make("p", isError ? "empty-hint error-text" : "empty-hint", text);
}

function setStatus(text, kind = "") {
  ui.status.textContent = text;
  ui.status.className = kind ? `status status-${kind}` : "status";
  ui.status.title = text;
}

function setTreeHint(text, isError = false) {
  ui.dbTree.replaceChildren(makeHint(text, isError));
}

function showConnectError(message) {
  ui.connectError.hidden = !message;
  ui.connectError.textContent = message || "";
}

function connectionTargetLabel(target) {
  const address = `${target.host}:${target.port}`;
  const auth = target.user ? `${target.user}@${address}` : address;
  return target.database ? `${auth} / ${target.database}` : auth;
}

function renderServerInfo() {
  const target = state.connectionTarget;
  if (!state.sessionId || !target) {
    ui.serverInfo.textContent = "未连接";
    ui.serverInfo.removeAttribute("title");
    return;
  }
  const backendLabel = state.kind === "redis" ? "Redis" : "MySQL";
  const backend = state.serverVersion ? `${backendLabel} ${state.serverVersion}` : backendLabel;
  const text = `已连接 · ${backend} · ${connectionTargetLabel(target)}`;
  ui.serverInfo.textContent = text;
  ui.serverInfo.title = text;
}

// ---------- API client ----------

class ApiError extends Error {
  constructor(message, { code = "http_error", status = 0, mysqlCode = 0 } = {}) {
    super(message);
    this.name = "ApiError";
    this.code = code;
    this.status = status;
    this.mysqlCode = mysqlCode;
  }
}

async function apiFetch(path, { method = "GET", json, signal } = {}) {
  const headers = {};
  let body;
  if (json !== undefined) {
    headers["Content-Type"] = "application/json; charset=utf-8";
    body = JSON.stringify(json);
  }
  let response;
  try {
    response = await fetch(path, { method, headers, body, signal });
  } catch (err) {
    if (err && err.name === "AbortError") throw err;
    throw new ApiError("无法连接服务，请确认 sqlclient 仍在运行", { code: "network_error" });
  }
  if (response.status === 204) return null;

  let data = null;
  const text = await response.text();
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (!response.ok) {
    const detail = data && data.error ? data.error : null;
    throw new ApiError(
      detail && detail.message ? detail.message : `请求失败（HTTP ${response.status}）`,
      {
        code: detail && detail.code ? detail.code : "http_error",
        status: response.status,
        mysqlCode: detail && detail.mysqlCode ? detail.mysqlCode : 0,
      },
    );
  }
  return data;
}

function formatError(err) {
  if (!err) return "未知错误";
  if (err.code === "mysql_error" && err.mysqlCode) {
    return `MySQL ${err.mysqlCode}: ${err.message}`;
  }
  return err.message || "请求失败";
}

// ---------- Formatting helpers ----------

function formatMs(ms) {
  const n = Number(ms);
  if (!Number.isFinite(n)) return "-";
  if (n < 10) return `${n.toFixed(2)} ms`;
  if (n < 1000) return `${n.toFixed(1)} ms`;
  return `${(n / 1000).toFixed(2)} s`;
}

function formatNumber(value) {
  const n = Number(value);
  if (!Number.isFinite(n)) return String(value);
  return n.toLocaleString("zh-CN");
}

function formatTime(timestamp) {
  const d = new Date(timestamp);
  if (Number.isNaN(d.getTime())) return "";
  return d.toLocaleString("zh-CN", { hour12: false });
}

function makeTimestamp() {
  const d = new Date();
  const pad = (n) => String(n).padStart(2, "0");
  return (
    `${d.getFullYear()}${pad(d.getMonth() + 1)}${pad(d.getDate())}-` +
    `${pad(d.getHours())}${pad(d.getMinutes())}${pad(d.getSeconds())}`
  );
}

function truncate(text, limit) {
  const s = String(text ?? "");
  return s.length > limit ? `${s.slice(0, limit)}…` : s;
}

function quoteIdentifier(name) {
  return "`" + String(name).replace(/`/g, "``") + "`";
}

// ---------- Metadata cache (shared by object tree and SQL hints) ----------

function columnCacheKey(dbName, tableName) {
  return `${dbName}\u0000${tableName}`;
}

function clearMetadataCaches() {
  state.tableCache.clear();
  state.tablePromises.clear();
  state.columnCache.clear();
  state.columnPromises.clear();
}

function peekTables(dbName) {
  return state.tableCache.has(dbName) ? state.tableCache.get(dbName) : null;
}

function peekColumns(dbName, tableName) {
  const key = columnCacheKey(dbName, tableName);
  return state.columnCache.has(key) ? state.columnCache.get(key) : null;
}

function listCachedColumns() {
  const result = [];
  for (const [key, columns] of state.columnCache) {
    const sep = key.indexOf("\u0000");
    result.push({ db: key.slice(0, sep), table: key.slice(sep + 1), columns });
  }
  return result;
}

function getTables(dbName) {
  if (state.tableCache.has(dbName)) {
    return Promise.resolve(state.tableCache.get(dbName));
  }
  const pending = state.tablePromises.get(dbName);
  if (pending) return pending;
  const sid = state.sessionId;
  if (!sid) return Promise.resolve([]);
  const path = `/api/sessions/${encodeURIComponent(sid)}/databases/${encodeURIComponent(dbName)}/tables`;
  const promise = apiFetch(path).then((data) => {
    const tables = data && Array.isArray(data.tables) ? data.tables : [];
    if (state.sessionId === sid) state.tableCache.set(dbName, tables);
    return tables;
  });
  state.tablePromises.set(dbName, promise);
  promise
    .then(
      () => {},
      () => {},
    )
    .finally(() => {
      if (state.tablePromises.get(dbName) === promise) state.tablePromises.delete(dbName);
    });
  return promise;
}

function getColumns(dbName, tableName) {
  const key = columnCacheKey(dbName, tableName);
  if (state.columnCache.has(key)) {
    return Promise.resolve(state.columnCache.get(key));
  }
  const pending = state.columnPromises.get(key);
  if (pending) return pending;
  const sid = state.sessionId;
  if (!sid) return Promise.resolve([]);
  const path =
    `/api/sessions/${encodeURIComponent(sid)}` +
    `/databases/${encodeURIComponent(dbName)}` +
    `/tables/${encodeURIComponent(tableName)}/columns`;
  const promise = apiFetch(path).then((data) => {
    const columns = data && Array.isArray(data.columns) ? data.columns : [];
    if (state.sessionId === sid) state.columnCache.set(key, columns);
    return columns;
  });
  state.columnPromises.set(key, promise);
  promise
    .then(
      () => {},
      () => {},
    )
    .finally(() => {
      if (state.columnPromises.get(key) === promise) state.columnPromises.delete(key);
    });
  return promise;
}

function getRoutines(dbName) {
  const sid = state.sessionId;
  if (!sid) return Promise.resolve([]);
  const path = `/api/sessions/${encodeURIComponent(sid)}/databases/${encodeURIComponent(dbName)}/routines`;
  return apiFetch(path).then((data) => (data && Array.isArray(data.routines) ? data.routines : []));
}

function prefetchTablesForCurrentDb() {
  if (!state.sessionId) return;
  if (state.kind === "redis") return;
  const dbName = ui.queryDb.value || state.defaultDatabase;
  if (!dbName) return;
  getTables(dbName).catch(() => {});
}

// ---------- Backend kind (MySQL / Redis) ----------

function formKind() {
  return ui.kind.value === "redis" ? "redis" : "mysql";
}

function applyKindForm(kind) {
  const normalized = kind === "redis" ? "redis" : "mysql";
  const redis = normalized === "redis";
  state.formKind = normalized;
  if (ui.kind.value !== normalized) ui.kind.value = normalized;
  ui.userLabel.textContent = "用户名";
  ui.user.placeholder = redis ? "可留空" : "root";
  ui.password.placeholder = "密码";
  ui.databaseLabel.textContent = redis ? "DB 编号" : "数据库";
  ui.database.placeholder = redis ? "0" : "可选";
  if (ui.tlsPreferred) {
    ui.tlsPreferred.hidden = redis;
    ui.tlsPreferred.disabled = redis;
  }
  if (redis && ui.tls.value === "preferred") ui.tls.value = "false";
  ui.editor.placeholder = redis
    ? "输入 Redis 命令，Ctrl/Cmd + Enter 执行"
    : "输入 SQL，Ctrl/Cmd + Enter 执行";
  ui.refreshDbsBtn.title = redis ? "刷新 Key 列表" : "刷新数据库列表";
  if (suggestions) suggestions.hide();
}

function handleKindChange() {
  const previous = state.formKind === "redis" ? "redis" : "mysql";
  const next = formKind();
  if (previous === next) return;
  const previousDefaultPort = previous === "redis" ? "6379" : "3306";
  const nextDefaultPort = next === "redis" ? "6379" : "3306";
  const currentPort = ui.port.value.trim();
  if (!currentPort || currentPort === previousDefaultPort) ui.port.value = nextDefaultPort;
  if (next === "redis") {
    if (ui.user.value.trim() === "root") ui.user.value = "";
    if (ui.tls.value === "preferred") ui.tls.value = "false";
  } else if (ui.user.value.trim() === "") {
    ui.user.value = "root";
  }
  applyKindForm(next);
}

// ---------- Connection profiles & password controls ----------

let passwordVisible = false;

function setPasswordVisible(visible) {
  passwordVisible = Boolean(visible);
  ui.password.type = passwordVisible ? "text" : "password";
  ui.togglePasswordBtn.textContent = passwordVisible ? "隐藏" : "显示";
  ui.togglePasswordBtn.setAttribute("aria-label", passwordVisible ? "隐藏密码" : "显示密码");
  ui.togglePasswordBtn.setAttribute("aria-pressed", passwordVisible ? "true" : "false");
}

function fillConnForm(profile) {
  if (!profile) return;
  const kind = profile.kind === "redis" ? "redis" : "mysql";
  applyKindForm(kind);
  if (typeof profile.host === "string" && profile.host) ui.host.value = profile.host;
  if (Number.isFinite(Number(profile.port)) && Number(profile.port) > 0) {
    ui.port.value = String(profile.port);
  }
  ui.user.value = typeof profile.user === "string" ? profile.user : "";
  ui.password.value = "";
  ui.rememberPassword.checked = Boolean(profile.savePassword);
  ui.database.value = profile.database || "";
  const tlsAllowed =
    typeof profile.tls === "string" &&
    Array.from(ui.tls.options).some((option) => option.value === profile.tls && !option.disabled);
  if (tlsAllowed) {
    ui.tls.value = profile.tls;
  } else {
    ui.tls.value = kind === "redis" ? "false" : "preferred";
  }
  setPasswordVisible(false);
}

function resetConnForm() {
  applyKindForm("mysql");
  ui.host.value = "127.0.0.1";
  ui.port.value = "3306";
  ui.user.value = "root";
  ui.password.value = "";
  ui.rememberPassword.checked = false;
  ui.database.value = "";
  ui.tls.value = "preferred";
  setPasswordVisible(false);
  showConnectError("");
}

function profileLabel(profile) {
  if (profile && typeof profile.label === "string" && profile.label) return profile.label;
  if (profile?.kind === "redis") {
    const base = `${profile?.host || "127.0.0.1"}:${profile?.port || 6379}`;
    const auth = profile?.user ? `${profile.user}@${base}` : base;
    return profile?.database ? `Redis · ${auth} / db${profile.database}` : `Redis · ${auth}`;
  }
  const base = `${profile?.user || ""}@${profile?.host || ""}:${profile?.port || 3306}`;
  return profile?.database ? `${base} / ${profile.database}` : base;
}

async function restoreConnForm() {
  state.connections = [];
  state.selectedProfileId = "";
  try {
    state.connections = await listConnections(apiFetch);
  } catch (err) {
    showConnectError(`读取保存的连接失败：${formatError(err)}`);
    state.connections = [];
  }
  renderProfileSelect();
  if (state.connections.length) {
    const firstId = state.connections[0].id;
    state.selectedProfileId = firstId;
    renderProfileSelect();
    await applySelectedProfile(firstId);
  }
}

function renderProfileSelect() {
  ui.profileSelect.replaceChildren();
  const placeholder = make("option", "", "（新连接）");
  placeholder.value = "";
  ui.profileSelect.appendChild(placeholder);
  for (const profile of state.connections) {
    const option = make("option", "", profileLabel(profile));
    option.value = profile.id;
    ui.profileSelect.appendChild(option);
  }
  if (state.selectedProfileId && state.connections.some((profile) => profile.id === state.selectedProfileId)) {
    ui.profileSelect.value = state.selectedProfileId;
  } else {
    state.selectedProfileId = "";
    ui.profileSelect.value = "";
  }
  updateControls();
}

async function applySelectedProfile(id) {
  state.selectedProfileId = id;
  showConnectError("");
  if (!id) {
    state.loadingProfilePassword = false;
    resetConnForm();
    updateControls();
    return;
  }
  const profile = state.connections.find((item) => item.id === id);
  if (!profile) {
    state.loadingProfilePassword = false;
    updateControls();
    return;
  }
  fillConnForm(profile);
  if (!profile.hasPassword) {
    state.loadingProfilePassword = false;
    updateControls();
    return;
  }
  state.loadingProfilePassword = true;
  updateControls();
  try {
    const password = await loadConnectionPassword(apiFetch, id);
    if (state.selectedProfileId === id) ui.password.value = password;
  } catch (err) {
    if (state.selectedProfileId === id) {
      showConnectError(`读取保存的密码失败：${formatError(err)}`);
    }
  } finally {
    if (state.selectedProfileId === id) {
      state.loadingProfilePassword = false;
      updateControls();
    }
  }
}

function handleProfileSelect() {
  applySelectedProfile(ui.profileSelect.value);
}

async function handleDeleteProfile() {
  const id = ui.profileSelect.value;
  if (!id) return;
  const profile = state.connections.find((item) => item.id === id);
  if (!profile) return;
  if (!window.confirm(`确定删除保存的连接“${profileLabel(profile)}”吗？`)) return;
  try {
    await removeConnection(apiFetch, id);
  } catch (err) {
    showConnectError(`删除保存的连接失败：${formatError(err)}`);
    return;
  }
  state.connections = state.connections.filter((item) => item.id !== id);
  state.selectedProfileId = "";
  state.loadingProfilePassword = false;
  renderProfileSelect();
  updateControls();
  setStatus("已删除保存的连接");
}

function togglePasswordVisibility() {
  setPasswordVisible(!passwordVisible);
}

// ---------- Controls ----------

function hasResultColumns() {
  return Boolean(state.lastResult && Array.isArray(state.lastResult.columns) && state.lastResult.columns.length > 0);
}

function updateControls() {
  const connected = Boolean(state.sessionId);
  ui.connectBtn.disabled = state.connecting || state.busy || state.loadingProfilePassword;
  ui.connectBtn.textContent = state.connecting
    ? "连接中…"
    : state.loadingProfilePassword
      ? "加载密码…"
      : connected
        ? "切换连接"
        : "连接";
  ui.profileSelect.disabled = state.connecting || state.busy || state.loadingProfilePassword;
  ui.deleteProfileBtn.disabled =
    !ui.profileSelect.value || state.connecting || state.busy || state.loadingProfilePassword;
  ui.disconnectBtn.disabled = !connected || state.busy;
  ui.refreshDbsBtn.disabled = !connected || state.busy;
  ui.selectDbsBtn.disabled = !connected || !state.databases.length;
  ui.queryDb.disabled = !connected || state.busy;
  ui.editor.disabled = !connected;
  ui.runBtn.disabled = !connected || state.busy;
  ui.cancelBtn.hidden = !state.busy;
  const csvEnabled = hasResultColumns() && !state.busy;
  ui.copyBtn.disabled = !csvEnabled;
  ui.downloadBtn.disabled = !csvEnabled;
}

function switchTab(name) {
  if (!ui.panes[name]) return;
  state.activeTab = name;
  for (const tab of ui.tabs) {
    const active = tab.dataset.tab === name;
    tab.classList.toggle("active", active);
    tab.setAttribute("aria-selected", active ? "true" : "false");
  }
  for (const [key, pane] of Object.entries(ui.panes)) {
    pane.hidden = key !== name;
  }
}

// ---------- Layout controls (sidebar collapse / result resize) ----------

function loadUILayout() {
  try {
    const raw = localStorage.getItem(STORAGE_UI_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === "object" ? parsed : {};
  } catch {
    return {};
  }
}

function saveUILayout() {
  try {
    localStorage.setItem(
      STORAGE_UI_KEY,
      JSON.stringify({
        sidebarCollapsed: Boolean(state.sidebarCollapsed),
        resultRatio: Number.isFinite(state.resultRatio) ? state.resultRatio : 0.42,
      }),
    );
  } catch {
    // Layout preferences are optional.
  }
}

function applySidebarState(collapsed) {
  state.sidebarCollapsed = Boolean(collapsed);
  ui.layout.classList.toggle("sidebar-collapsed", state.sidebarCollapsed);
  ui.toggleSidebarBtn.setAttribute("aria-expanded", state.sidebarCollapsed ? "false" : "true");
  const label = state.sidebarCollapsed ? "展开左侧栏" : "收起左侧栏";
  ui.toggleSidebarBtn.setAttribute("aria-label", label);
  ui.toggleSidebarBtn.title = label;
  if (suggestions) suggestions.hide();
}

function toggleSidebar() {
  applySidebarState(!state.sidebarCollapsed);
  saveUILayout();
}

function applyResultRatio(ratio) {
  const clamped = Math.min(0.85, Math.max(0.15, ratio));
  state.resultRatio = clamped;
  ui.workspace.style.setProperty("--result-height", `${clamped * 100}%`);
}

function setupResultResizer() {
  const resizer = ui.resultResizer;
  const minResultHeight = 140;
  const minEditorHeight = 150;
  const resizerHeight = 8;
  let drag = null;

  function clampHeight(height) {
    const workspaceHeight = ui.workspace.clientHeight;
    const maxHeight = Math.max(minResultHeight, workspaceHeight - minEditorHeight - resizerHeight);
    return Math.min(Math.max(height, minResultHeight), maxHeight);
  }

  function setResultHeight(height) {
    const workspaceHeight = ui.workspace.clientHeight;
    if (!workspaceHeight) return;
    const clamped = clampHeight(height);
    applyResultRatio(clamped / workspaceHeight);
  }

  resizer.addEventListener("pointerdown", (event) => {
    if (event.button !== undefined && event.button !== 0) return;
    event.preventDefault();
    const startHeight = ui.resultSection.getBoundingClientRect().height;
    drag = { pointerId: event.pointerId, startY: event.clientY, startHeight };
    resizer.classList.add("dragging");
    if (typeof resizer.setPointerCapture === "function") {
      try {
        resizer.setPointerCapture(event.pointerId);
      } catch {
        // Pointer capture is an enhancement; dragging still works inside the bar.
      }
    }
  });

  resizer.addEventListener("pointermove", (event) => {
    if (!drag || event.pointerId !== drag.pointerId) return;
    event.preventDefault();
    setResultHeight(drag.startHeight + (drag.startY - event.clientY));
  });

  function endDrag(event) {
    if (!drag) return;
    if (event && event.pointerId !== undefined && event.pointerId !== drag.pointerId) return;
    drag = null;
    resizer.classList.remove("dragging");
    saveUILayout();
  }

  resizer.addEventListener("pointerup", endDrag);
  resizer.addEventListener("pointercancel", endDrag);
  resizer.addEventListener("keydown", (event) => {
    if (event.key !== "ArrowUp" && event.key !== "ArrowDown") return;
    event.preventDefault();
    const current = ui.resultSection.getBoundingClientRect().height;
    const step = event.shiftKey ? 64 : 24;
    setResultHeight(current + (event.key === "ArrowUp" ? step : -step));
    saveUILayout();
  });
}

function markDisconnected() {
  clearMetadataCaches();
  if (suggestions) suggestions.invalidate();
  state.sessionId = null;
  state.kind = "";
  state.serverVersion = "";
  state.defaultDatabase = "";
  state.connectionTarget = null;
  state.databases = [];
  state.selectedDbs.clear();
  state.lastResult = null;
  if (ui.dbSelectModal && !ui.dbSelectModal.hidden) {
    ui.dbSelectModal.hidden = true;
    syncModalOpenState();
  }
  renderServerInfo();
  ui.keyFilterRow.hidden = true;
  ui.keyFilter.value = "";
  if (ui.queryDbLabel) ui.queryDbLabel.textContent = "数据库";
  setTreeHint("未连接");
  const defaultOption = make("option", "", "（默认）");
  defaultOption.value = "";
  ui.queryDb.replaceChildren(defaultOption);
  renderResult(null);
  resetMessagePane();
  switchTab("result");
  updateControls();
}

function handleSessionLost(message) {
  markDisconnected();
  const text = message || "会话不存在或已过期，请重新连接";
  showConnectError(text);
  setStatus("会话已失效", "error");
  openConnectModal();
}

async function closeBackendSession(sid) {
  if (!sid) return;
  try {
    await apiFetch(`/api/sessions/${encodeURIComponent(sid)}`, { method: "DELETE" });
  } catch {
    // The server may have already reaped the session; nothing else to do.
  }
}

// ---------- Connect / disconnect ----------

function openConnectModal() {
  if (!ui.connectModal || !ui.connectModal.hidden) return;
  ui.connectModal.hidden = false;
  syncModalOpenState();
  window.setTimeout(() => {
    if (!ui.connectModal.hidden) ui.host.focus();
  }, 0);
}

function closeConnectModal() {
  if (!ui.connectModal || ui.connectModal.hidden) return;
  ui.connectModal.hidden = true;
  syncModalOpenState();
  if (ui.newConnBtn) ui.newConnBtn.focus();
}

function syncModalOpenState() {
  const anyOpen =
    (ui.connectModal && !ui.connectModal.hidden) ||
    (ui.dbSelectModal && !ui.dbSelectModal.hidden);
  document.body.classList.toggle("modal-open", Boolean(anyOpen));
}

function openDbSelectModal() {
  if (!ui.dbSelectModal || !state.sessionId || !state.databases.length) return;
  renderDbSelectList();
  ui.dbSelectModal.hidden = false;
  syncModalOpenState();
  if (ui.closeDbModalBtn) ui.closeDbModalBtn.focus();
}

function closeDbSelectModal() {
  if (!ui.dbSelectModal || ui.dbSelectModal.hidden) return;
  ui.dbSelectModal.hidden = true;
  syncModalOpenState();
  if (ui.selectDbsBtn) ui.selectDbsBtn.focus();
}

function renderDbSelectList() {
  ui.dbSelectList.replaceChildren();
  for (const dbName of state.databases) {
    const isDefault = dbName === state.defaultDatabase;
    const item = make("label", "db-select-item");
    const checkbox = document.createElement("input");
    checkbox.type = "checkbox";
    checkbox.checked = isDefault || state.selectedDbs.has(dbName);
    if (isDefault) checkbox.disabled = true;
    checkbox.addEventListener("change", () => {
      if (checkbox.checked) state.selectedDbs.add(dbName);
      else state.selectedDbs.delete(dbName);
      renderTree();
    });
    item.appendChild(checkbox);
    item.appendChild(make("span", "db-select-name", dbName));
    if (isDefault) item.appendChild(make("span", "db-select-default", "默认"));
    ui.dbSelectList.appendChild(item);
  }
}

async function handleConnect(event) {
  if (event) event.preventDefault();
  if (state.connecting || state.busy) return;

  showConnectError("");
  const kind = formKind();
  const host = ui.host.value.trim() || "127.0.0.1";
  const port = Number(ui.port.value);
  const user = ui.user.value.trim();
  const password = ui.password.value;
  const database = ui.database.value.trim();
  const tls = ui.tls.value;
  const savePassword = ui.rememberPassword.checked;

  if (kind === "mysql" && !user) {
    showConnectError("请输入用户名");
    ui.user.focus();
    return;
  }
  if (!Number.isInteger(port) || port < 1 || port > 65535) {
    showConnectError("端口必须是 1-65535 之间的整数");
    ui.port.focus();
    return;
  }
  if (host.includes("/") || host.includes("\\") || /\s/.test(host)) {
    showConnectError("主机名格式无效");
    ui.host.focus();
    return;
  }

  if (state.sessionId) {
    const oldSid = state.sessionId;
    state.sessionId = null;
    markDisconnected();
    await closeBackendSession(oldSid);
  }

  state.connecting = true;
  updateControls();
  setStatus("连接中…");

  // Guard against a stalled request (e.g. an unreachable MySQL host) leaving
  // the button stuck on "连接中…" forever.
  const controller = new AbortController();
  const timeout = window.setTimeout(() => controller.abort(), CONNECT_TIMEOUT_MS);

  try {
    const info = await apiFetch("/api/connect", {
      method: "POST",
      json: { kind, host, port, user, password, database, tls },
      signal: controller.signal,
    });
    window.clearTimeout(timeout);
    state.sessionId = info.sessionId;
    state.kind = info.kind === "redis" ? "redis" : kind;
    state.serverVersion = info.serverVersion || "";
    state.defaultDatabase = info.database || "";
    state.connectionTarget = {
      kind: state.kind,
      host,
      port,
      user,
      database: state.defaultDatabase,
    };
    state.selectedDbs.clear();
    renderServerInfo();
    ui.queryDbLabel.textContent = state.kind === "redis" ? "DB" : "数据库";
    ui.keyFilterRow.hidden = state.kind !== "redis";
    setStatus("");
    state.connecting = false;
    updateControls();
    closeConnectModal();
    try {
      const saved = await saveConnection(apiFetch, {
        kind,
        host,
        port,
        user,
        password,
        database,
        tls,
        savePassword,
      });
      state.connections = await listConnections(apiFetch);
      if (saved && saved.id) state.selectedProfileId = saved.id;
      renderProfileSelect();
    } catch (err) {
      showConnectError(`连接成功，但保存连接配置失败：${formatError(err)}`);
      setStatus("连接成功，但保存连接配置失败", "error");
    }
    await loadDatabases();
    if (state.sessionId) {
      ui.editor.focus();
    }
  } catch (err) {
    if (err && err.name === "AbortError") {
      showConnectError("连接请求超时，请检查数据库地址和网络后重试");
      setStatus("连接超时", "error");
    } else {
      showConnectError(formatError(err));
      setStatus("连接失败", "error");
    }
  } finally {
    window.clearTimeout(timeout);
    state.connecting = false;
    updateControls();
  }
}

async function handleDisconnect() {
  const sid = state.sessionId;
  if (!sid || state.busy) return;
  state.sessionId = null;
  markDisconnected();
  showConnectError("");
  setStatus("");
  await closeBackendSession(sid);
}

// ---------- Database / table / column browsing ----------

function refreshDatabases() {
  if (!state.sessionId || state.busy) return;
  clearMetadataCaches();
  if (suggestions) suggestions.invalidate();
  loadDatabases();
}

async function loadDatabases() {
  const sid = state.sessionId;
  if (!sid) return;
  setTreeHint("加载数据库…");
  try {
    const data = await apiFetch(`/api/sessions/${encodeURIComponent(sid)}/databases`);
    if (state.sessionId !== sid) return;
    state.databases = Array.isArray(data.databases) ? data.databases : [];
    renderDbSelect();
    renderTree();
    updateControls();
    prefetchTablesForCurrentDb();
  } catch (err) {
    if (state.sessionId !== sid) return;
    if (err.code === "session_not_found") {
      handleSessionLost();
      return;
    }
    setTreeHint(`加载数据库失败：${formatError(err)}`, true);
  }
}

function renderDbSelect() {
  const current = ui.queryDb.value;
  ui.queryDb.replaceChildren();
  const defaultOption = make(
    "option",
    "",
    state.defaultDatabase ? `默认（${state.defaultDatabase}）` : "（默认）",
  );
  defaultOption.value = "";
  ui.queryDb.appendChild(defaultOption);
  for (const name of state.databases) {
    const option = make("option", "", name);
    option.value = name;
    ui.queryDb.appendChild(option);
  }
  if (current && state.databases.includes(current)) {
    ui.queryDb.value = current;
  } else {
    ui.queryDb.value = "";
  }
}

function renderTree() {
  ui.dbTree.replaceChildren();
  if (!state.databases.length) {
    setTreeHint("没有可见的数据库");
    return;
  }
  const visible = state.databases.filter(
    (name) => name === state.defaultDatabase || state.selectedDbs.has(name),
  );
  if (!visible.length) {
    setTreeHint("未选择数据库");
    return;
  }
  const redis = state.kind === "redis";
  for (const dbName of visible) {
    ui.dbTree.appendChild(redis ? createRedisDbNode(dbName) : createDbNode(dbName));
  }
}

function createDbNode(dbName) {
  const node = make("div", "db-node");
  const toggle = make("button", "db-toggle");
  toggle.type = "button";
  toggle.setAttribute("aria-expanded", "false");
  toggle.appendChild(make("span", "db-name", dbName));

  const children = make("div", "db-children");
  children.hidden = true;

  const loadState = { loaded: false, loading: false };
  toggle.addEventListener("click", async () => {
    const expanded = toggle.getAttribute("aria-expanded") === "true";
    toggle.setAttribute("aria-expanded", expanded ? "false" : "true");
    children.hidden = expanded;
    if (!expanded && !loadState.loaded && !loadState.loading) {
      await loadTablesForNode(dbName, children, loadState);
    }
  });

  node.append(toggle, children);
  return node;
}

function createRedisDbNode(dbName) {
  const node = make("div", "db-node");
  const toggle = make("button", "db-toggle");
  toggle.type = "button";
  toggle.setAttribute("aria-expanded", "false");
  toggle.appendChild(make("span", "db-name", dbName));

  const children = make("div", "db-children");
  children.hidden = true;

  const loadState = {
    loaded: false,
    loading: false,
    cursor: 0,
    done: false,
    count: 0,
    listBox: null,
  };
  toggle.addEventListener("click", async () => {
    const expanded = toggle.getAttribute("aria-expanded") === "true";
    toggle.setAttribute("aria-expanded", expanded ? "false" : "true");
    children.hidden = expanded;
    if (!expanded && !loadState.loaded && !loadState.loading) {
      await loadRedisKeys(dbName, children, loadState, false);
    }
  });

  node.append(toggle, children);
  return node;
}

async function loadRedisKeys(dbName, container, loadState, append) {
  const sid = state.sessionId;
  if (!sid || loadState.loading) return;
  loadState.loading = true;
  const pattern = ui.keyFilter.value.trim();
  if (!append) {
    container.replaceChildren(makeHint("加载 Key…"));
  }
  try {
    const query = new URLSearchParams({
      db: dbName,
      cursor: String(append ? loadState.cursor : 0),
      match: pattern,
      count: "100",
    });
    const page = await apiFetch(
      `/api/sessions/${encodeURIComponent(sid)}/redis/keys?${query.toString()}`,
    );
    if (state.sessionId !== sid) return;
    if (!append) {
      container.replaceChildren();
      loadState.listBox = make("div", "key-list");
      container.appendChild(loadState.listBox);
      loadState.count = 0;
    }
    const keys = Array.isArray(page.keys) ? page.keys : [];
    for (const key of keys) {
      loadState.listBox.appendChild(createKeyRow(dbName, key, container));
    }
    loadState.count += keys.length;
    loadState.cursor = Number(page.cursor) || 0;
    loadState.done = Boolean(page.done);
    loadState.loaded = true;

    const oldFooter = container.querySelector(".key-page-footer");
    if (oldFooter) oldFooter.remove();
    const footer = make("div", "key-page-footer");
    if (!loadState.count) {
      footer.appendChild(makeHint(pattern ? "没有匹配的 Key" : "没有 Key"));
    } else {
      footer.appendChild(make("p", "key-page-hint", `${loadState.count} 个 Key`));
    }
    if (!loadState.done) {
      const more = make("button", "btn btn-ghost btn-small key-load-more", "加载更多");
      more.type = "button";
      more.addEventListener("click", () => {
        loadRedisKeys(dbName, container, loadState, true);
      });
      footer.appendChild(more);
    }
    container.appendChild(footer);
  } catch (err) {
    if (state.sessionId !== sid) return;
    if (err.code === "session_not_found") {
      handleSessionLost();
      return;
    }
    if (!append) {
      container.replaceChildren(makeHint(`加载 Key 失败：${formatError(err)}`, true));
    } else {
      const oldFooter = container.querySelector(".key-page-footer");
      if (oldFooter) oldFooter.remove();
      const footer = make("div", "key-page-footer");
      footer.appendChild(makeHint(`加载更多失败：${formatError(err)}`, true));
      const retry = make("button", "btn btn-ghost btn-small", "重试");
      retry.type = "button";
      retry.addEventListener("click", () => {
        loadRedisKeys(dbName, container, loadState, true);
      });
      footer.appendChild(retry);
      container.appendChild(footer);
    }
  } finally {
    loadState.loading = false;
  }
}

function createKeyRow(dbName, keyInfo, container) {
  const row = make("div", "table-row key-row");
  const button = make("button", "table-name key-name", keyInfo.key);
  button.type = "button";
  const ttlText =
    typeof keyInfo.ttl === "number" && keyInfo.ttl >= 0
      ? `${keyInfo.ttl} 秒后过期`
      : keyInfo.ttl === -1
        ? "永不过期"
        : "TTL 未知";
  button.title = `点击自动执行预览命令\n类型：${keyInfo.type || "未知"} · ${ttlText}`;
  button.addEventListener("click", () => {
    container.querySelectorAll(".key-row.selected").forEach((node) => node.classList.remove("selected"));
    row.classList.add("selected");
    runRedisPreview(dbName, keyInfo);
  });
  row.appendChild(button);
  row.appendChild(make("span", "table-kind key-type", keyInfo.type || "?"));
  if (typeof keyInfo.ttl === "number" && keyInfo.ttl >= 0) {
    row.appendChild(make("span", "key-ttl", `${keyInfo.ttl}s`));
  }
  return row;
}

function quoteRedisArg(value) {
  const text = String(value);
  if (text && /^[A-Za-z0-9_:.\-@/]+$/.test(text)) return text;
  return (
    '"' +
    text
      .replace(/\\/g, "\\\\")
      .replace(/"/g, '\\"')
      .replace(/\n/g, "\\n")
      .replace(/\r/g, "\\r")
      .replace(/\t/g, "\\t") +
    '"'
  );
}

function runRedisPreview(dbName, keyInfo) {
  if (suggestions) suggestions.hide();
  const arg = quoteRedisArg(keyInfo.key);
  let command;
  switch (keyInfo.type) {
    case "string":
      command = `GET ${arg}`;
      break;
    case "hash":
      command = `HGETALL ${arg}`;
      break;
    case "list":
      command = `LRANGE ${arg} 0 99`;
      break;
    case "set":
      command = `SMEMBERS ${arg}`;
      break;
    case "zset":
      command = `ZRANGE ${arg} 0 99 WITHSCORES`;
      break;
    case "stream":
      command = `XRANGE ${arg} - +`;
      break;
    default:
      command = `TYPE ${arg}`;
  }
  ui.editor.value = command;
  if (Array.from(ui.queryDb.options).some((option) => option.value === dbName)) {
    ui.queryDb.value = dbName;
  }
  ui.editor.focus();
  ui.editor.setSelectionRange(command.length, command.length);
  if (state.busy) {
    setStatus(`正在执行上一条命令，已插入 ${keyInfo.key} 的预览命令`, "error");
    return;
  }
  setStatus(`执行 ${keyInfo.key} 的预览命令`);
  runQuery();
}

async function loadTablesForNode(dbName, container, loadState) {
  const sid = state.sessionId;
  if (!sid) return;
  loadState.loading = true;
  container.replaceChildren(makeHint("加载表…"));
  try {
    const tables = await getTables(dbName);
    if (state.sessionId !== sid) return;
    loadState.loaded = true;
    container.replaceChildren();
    renderTables(container, dbName, tables);
    await loadRoutinesForNode(dbName, container);
    if (!container.childElementCount) {
      container.appendChild(makeHint("没有对象"));
    }
  } catch (err) {
    if (state.sessionId !== sid) return;
    if (err.code === "session_not_found") {
      handleSessionLost();
      return;
    }
    const wrap = make("div", "tree-error");
    wrap.appendChild(makeHint(`加载失败：${formatError(err)}`, true));
    const retry = make("button", "btn btn-ghost btn-small", "重试");
    retry.type = "button";
    retry.addEventListener("click", () => {
      loadState.loading = false;
      loadState.loaded = false;
      loadTablesForNode(dbName, container, loadState);
    });
    wrap.appendChild(retry);
    container.replaceChildren(wrap);
  } finally {
    loadState.loading = false;
  }
}

async function loadRoutinesForNode(dbName, container) {
  const sid = state.sessionId;
  if (!sid) return;
  try {
    const routines = await getRoutines(dbName);
    if (state.sessionId !== sid) return;
    renderRoutines(container, dbName, routines);
  } catch (err) {
    if (state.sessionId !== sid) return;
    if (err.code === "session_not_found") {
      handleSessionLost();
      return;
    }
    container.appendChild(makeHint(`加载存储过程/函数失败：${formatError(err)}`, true));
  }
}

function renderRoutines(container, dbName, routines) {
  const procedures = routines.filter((item) => String(item.type || "").toUpperCase() === "PROCEDURE");
  const functions = routines.filter((item) => String(item.type || "").toUpperCase() === "FUNCTION");
  if (procedures.length) container.appendChild(createRoutineGroup(container, dbName, "存储过程", procedures));
  if (functions.length) container.appendChild(createRoutineGroup(container, dbName, "函数", functions));
}

function createTreeGroup(label, items, renderItem) {
  const node = make("div", "table-node");
  const row = make("div", "table-row");
  const toggle = make("button", "table-name", `${label} (${items.length})`);
  toggle.type = "button";
  toggle.title = `展开${label}`;
  row.appendChild(toggle);
  const list = make("div", "columns-list");
  list.hidden = true;
  toggle.addEventListener("click", () => {
    list.hidden = !list.hidden;
  });
  for (const item of items) {
    list.appendChild(renderItem(item));
  }
  node.append(row, list);
  return node;
}

function createRoutineGroup(container, dbName, label, routines) {
  return createTreeGroup(label, routines, (routine) => {
    const item = make("div", "routine-item");
    const kind = String(routine.type || "").toUpperCase() === "FUNCTION" ? "FUNCTION" : "PROCEDURE";
    const button = make("button", "routine-name", routine.name || "");
    button.type = "button";
    const details = [];
    if (routine.comment) details.push(routine.comment);
    if (routine.returns) details.push(`返回 ${routine.returns}`);
    button.title = details.length ? details.join("\n") : `执行 SHOW CREATE ${kind}`;
    button.addEventListener("click", () => {
      container.querySelectorAll(".routine-item.selected").forEach((n) => n.classList.remove("selected"));
      item.classList.add("selected");
      showRoutineDefinition(dbName, { ...routine, kind });
    });
    item.appendChild(button);
    return item;
  });
}

function showRoutineDefinition(dbName, routine) {
  if (suggestions) suggestions.hide();
  const command = `SHOW CREATE ${routine.kind} ${quoteIdentifier(dbName)}.${quoteIdentifier(routine.name)};`;
  ui.editor.value = command;
  if (Array.from(ui.queryDb.options).some((option) => option.value === dbName)) {
    ui.queryDb.value = dbName;
  }
  ui.editor.focus();
  ui.editor.setSelectionRange(command.length, command.length);
  if (state.busy) {
    setStatus("正在执行上一条查询，已插入查看命令", "error");
    return;
  }
  setStatus(`查看 ${routine.name}`);
  runQuery();
}

function renderTables(container, dbName, tables) {
  if (!tables.length) return;
  container.appendChild(createTreeGroup("表", tables, (table) => createTableNode(container, dbName, table)));
}

function createTableNode(container, dbName, table) {
  const node = make("div", "table-node");
  const row = make("div", "table-row");
  const button = make("button", "table-name", table.name);
  button.type = "button";
  button.title = table.comment ? `点击生成预览查询\n${table.comment}` : "点击生成预览查询";
  row.appendChild(button);
  if (table.type && table.type !== "BASE TABLE") {
    row.appendChild(make("span", "table-kind", table.type === "VIEW" ? "视图" : table.type));
  }

  const columnsToggle = make("button", "table-columns-toggle", "字段");
  columnsToggle.type = "button";
  columnsToggle.title = "展开/折叠字段";
  columnsToggle.setAttribute("aria-expanded", "false");
  row.appendChild(columnsToggle);

  const columnsBox = make("div", "columns-list");
  columnsBox.hidden = true;
  let columnsLoaded = false;
  let columnsLoading = false;

  async function loadColumns() {
    if (columnsLoaded || columnsLoading) return;
    const sid = state.sessionId;
    if (!sid) return;
    columnsLoading = true;
    columnsBox.replaceChildren(makeHint("加载字段…"));
    try {
      const columns = await getColumns(dbName, table.name);
      if (state.sessionId !== sid) return;
      renderColumns(columnsBox, columns);
      columnsLoaded = true;
    } catch (err) {
      if (state.sessionId !== sid) return;
      if (err.code === "session_not_found") {
        handleSessionLost();
        return;
      }
      columnsBox.replaceChildren(makeHint(`加载字段失败：${formatError(err)}`, true));
    } finally {
      columnsLoading = false;
    }
  }

  button.addEventListener("click", () => {
    container.querySelectorAll(".table-row.selected").forEach((n) => n.classList.remove("selected"));
    row.classList.add("selected");
    insertPreview(dbName, table.name);
  });

  columnsToggle.addEventListener("click", () => {
    const expanded = !columnsBox.hidden;
    columnsBox.hidden = expanded;
    columnsToggle.setAttribute("aria-expanded", expanded ? "false" : "true");
    if (!expanded) loadColumns();
  });

  node.append(row, columnsBox);
  return node;
}

function renderColumns(container, columns) {
  container.replaceChildren();
  if (!columns.length) {
    container.appendChild(makeHint("没有字段"));
    return;
  }
  for (const col of columns) {
    const row = make("div", "column-row");
    row.appendChild(make("span", "column-name", col.name || ""));
    row.appendChild(make("span", "column-type", col.type || ""));
    if (col.key === "PRI") {
      row.appendChild(make("span", "column-key", "PK"));
    } else if (col.key) {
      row.appendChild(make("span", "column-key", col.key));
    }
    const details = [col.nullable === false ? "NOT NULL" : "NULL"];
    if (col.default !== null && col.default !== undefined) details.push(`默认值: ${col.default}`);
    if (col.extra) details.push(col.extra);
    if (col.comment) details.push(col.comment);
    row.title = details.join(" · ");
    container.appendChild(row);
  }
}

function insertPreview(dbName, tableName) {
  if (suggestions) suggestions.hide();
  ui.editor.value =
    `SELECT * FROM ${quoteIdentifier(dbName)}.${quoteIdentifier(tableName)} LIMIT 100;`;
  if (Array.from(ui.queryDb.options).some((o) => o.value === dbName)) {
    ui.queryDb.value = dbName;
  }
  ui.editor.focus();
  const end = ui.editor.value.length;
  ui.editor.setSelectionRange(end, end);
  setStatus(`已插入 ${dbName}.${tableName} 的预览查询`);
}

// ---------- Query execution ----------

function handleEditorKeydown(event) {
  if ((event.ctrlKey || event.metaKey) && event.key === "Enter") {
    event.preventDefault();
    if (suggestions) suggestions.hide();
    runQuery();
    return;
  }
  if (event.ctrlKey && event.code === "Space") {
    event.preventDefault();
    if (suggestions) suggestions.trigger();
    return;
  }
  if (suggestions && suggestions.handleKeydown(event)) return;
  if (event.key === "Tab" && !event.ctrlKey && !event.metaKey && !event.altKey) {
    event.preventDefault();
    const start = ui.editor.selectionStart;
    const end = ui.editor.selectionEnd;
    const value = ui.editor.value;
    ui.editor.value = `${value.slice(0, start)}  ${value.slice(end)}`;
    const pos = start + 2;
    ui.editor.setSelectionRange(pos, pos);
  }
}

function renderMessage({ kind = "info", title, lines = [] }) {
  ui.messageContent.replaceChildren();
  let className = "message-card";
  if (kind === "error") className += " error";
  if (kind === "success") className += " success";
  const card = make("div", className);
  card.appendChild(make("strong", "", title));
  for (const line of lines) {
    card.appendChild(make("div", "message-line", line));
  }
  ui.messageContent.appendChild(card);
}

function resetMessagePane() {
  ui.messageContent.replaceChildren(makeHint("暂无消息"));
}

function successLines(result) {
  const lines = [];
  if (result.statementType === "exec") {
    lines.push(`影响行数：${formatNumber(result.affectedRows || 0)}`);
    if (result.lastInsertId && result.lastInsertId > 0) {
      lines.push(`最后插入 ID：${result.lastInsertId}`);
    }
  } else {
    lines.push(`返回行数：${formatNumber(result.rowCount || 0)} 行`);
    lines.push(`列数：${(result.columns || []).length}`);
    if (result.truncated) {
      lines.push(
        `结果已截断：仅显示前 ${formatNumber(result.rowCount || 0)} 行（受服务端 -max-rows 限制）`,
      );
    }
  }
  lines.push(`耗时：${formatMs(result.durationMs)}`);
  if (result.database) lines.push(`数据库：${result.database}`);
  return lines;
}

async function runQuery() {
  if (!state.sessionId || state.busy) return;
  if (suggestions) suggestions.hide();

  const selected = ui.editor.value.slice(ui.editor.selectionStart, ui.editor.selectionEnd);
  const sql = (selected.trim() ? selected : ui.editor.value).trim();
  if (!sql) {
    const label = state.kind === "redis" ? "命令" : "SQL";
    setStatus(`请输入${label}`, "error");
    renderMessage({ kind: "error", title: "无法执行", lines: [`${label}不能为空。`] });
    switchTab("message");
    return;
  }

  const sid = state.sessionId;
  const database = ui.queryDb.value;
  const controller = new AbortController();
  state.abortController = controller;
  state.busy = true;
  updateControls();
  setStatus("执行中…");

  try {
    const result = await apiFetch(`/api/sessions/${encodeURIComponent(sid)}/query`, {
      method: "POST",
      json: { sql, database },
      signal: controller.signal,
    });
    if (state.sessionId !== sid) return;

    state.lastResult = result;
    renderResult(result);
    renderMessage({
      kind: "success",
      title:
        state.kind === "redis"
          ? "命令成功"
          : result.statementType === "exec"
            ? "执行成功"
            : "查询成功",
      lines: successLines(result),
    });
    addHistory({
      sql,
      database,
      at: Date.now(),
      ok: true,
      statementType: result.statementType,
      durationMs: result.durationMs,
      rowCount: result.rowCount,
      affectedRows: result.affectedRows,
      truncated: Boolean(result.truncated),
    });
    const summary =
      result.statementType === "exec"
        ? `执行成功 · 影响 ${formatNumber(result.affectedRows || 0)} 行 · ${formatMs(result.durationMs)}`
        : `返回 ${formatNumber(result.rowCount || 0)} 行${result.truncated ? "（已截断）" : ""} · ${formatMs(result.durationMs)}`;
    setStatus(summary, "ok");
    switchTab("result");
  } catch (err) {
    if (err && err.name === "AbortError") {
      if (state.sessionId === sid) {
        setStatus("查询已取消");
        renderMessage({ kind: "info", title: "查询已取消", lines: ["已中止本次查询。"] });
        switchTab("message");
      }
      return;
    }
    if (state.sessionId !== sid) return;
    if (err.code === "session_not_found") {
      handleSessionLost("会话不存在或已过期，请重新连接");
      renderMessage({
        kind: "error",
        title: "会话已失效",
        lines: ["会话不存在或已过期，请重新连接数据库。"],
      });
      switchTab("message");
      return;
    }
    const message = formatError(err);
    addHistory({ sql, database, at: Date.now(), ok: false, error: message });
    renderMessage({ kind: "error", title: "执行失败", lines: [message] });
    setStatus("执行失败", "error");
    switchTab("message");
  } finally {
    if (state.abortController === controller) {
      state.abortController = null;
      state.busy = false;
      updateControls();
    }
  }
}

function cancelQuery() {
  if (!state.abortController) return;
  setStatus("正在取消…");
  state.abortController.abort();
}

// ---------- Result rendering ----------

const JSON_CELL_MAX_CHARS = 200000;

// formatJsonCell returns a pretty-printed copy of JSON object/array text, or
// null when the value is not a JSON container.
function formatJsonCell(text) {
  if (text.length > JSON_CELL_MAX_CHARS) return null;
  const trimmed = text.trim();
  if (!trimmed || (trimmed[0] !== "{" && trimmed[0] !== "[")) return null;
  try {
    const parsed = JSON.parse(trimmed);
    if (parsed === null || typeof parsed !== "object") return null;
    return JSON.stringify(parsed, null, 2);
  } catch {
    return null;
  }
}

function appendJsonHighlighted(container, pretty) {
  const tokenRe = /("(?:\\.|[^"\\])*")(\s*:)?|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g;
  let last = 0;
  let match;
  while ((match = tokenRe.exec(pretty)) !== null) {
    if (match.index > last) {
      container.appendChild(document.createTextNode(pretty.slice(last, match.index)));
    }
    const token = match[0];
    let cls = "json-number";
    if (match[1] !== undefined) {
      cls = match[2] !== undefined ? "json-key" : "json-string";
    } else if (token === "true" || token === "false") {
      cls = "json-boolean";
    } else if (token === "null") {
      cls = "json-null";
    }
    container.appendChild(make("span", cls, token));
    last = match.index + token.length;
  }
  if (last < pretty.length) {
    container.appendChild(document.createTextNode(pretty.slice(last)));
  }
}

function renderResult(result) {
  const pane = ui.panes.result;
  pane.replaceChildren();

  if (!result) {
    pane.appendChild(makeHint("暂无结果"));
    return;
  }

  const summary = make("div", "result-summary");
  if (result.statementType === "exec") {
    summary.appendChild(
      make(
        "span",
        "",
        `执行成功 · 影响 ${formatNumber(result.affectedRows || 0)} 行 · 耗时 ${formatMs(result.durationMs)}`,
      ),
    );
    if (result.lastInsertId && result.lastInsertId > 0) {
      summary.appendChild(make("span", "", `最后插入 ID：${result.lastInsertId}`));
    }
    pane.appendChild(summary);
    return;
  }

  const columns = Array.isArray(result.columns) ? result.columns : [];
  const rows = Array.isArray(result.rows) ? result.rows : [];
  summary.appendChild(
    make(
      "span",
      "",
      `${formatNumber(result.rowCount ?? rows.length)} 行 · ${columns.length} 列 · 耗时 ${formatMs(result.durationMs)}`,
    ),
  );
  if (result.truncated) {
    summary.appendChild(
      make("span", "badge badge-warn", `已截断：仅显示前 ${formatNumber(result.rowCount ?? rows.length)} 行`),
    );
  }
  pane.appendChild(summary);

  if (!columns.length) {
    pane.appendChild(makeHint("查询成功，但没有返回列"));
    return;
  }
  if (!rows.length) {
    pane.appendChild(makeHint("查询成功，但没有数据行"));
    return;
  }

  const table = make("table", "result-table");
  const thead = make("thead");
  const headRow = make("tr");
  for (const col of columns) {
    const th = make("th");
    th.scope = "col";
    th.appendChild(make("span", "col-name", col.name || ""));
    if (col.type) th.appendChild(make("span", "col-type", col.type));
    headRow.appendChild(th);
  }
  thead.appendChild(headRow);
  table.appendChild(thead);

  const tbody = make("tbody");
  const fragment = document.createDocumentFragment();
  for (const row of rows) {
    const tr = make("tr");
    for (let i = 0; i < columns.length; i += 1) {
      const value = row[i];
      const td = make("td");
      if (value === null || value === undefined) {
        td.appendChild(make("span", "cell-null", "NULL"));
      } else if (value === "") {
        td.appendChild(make("span", "cell-empty", "''"));
      } else {
        const text = String(value);
        const pretty = formatJsonCell(text);
        if (pretty !== null) {
          td.classList.add("cell-json");
          const pre = make("pre", "json-cell");
          appendJsonHighlighted(pre, pretty);
          td.appendChild(pre);
        } else {
          td.textContent = text;
        }
        if (text.length > 80) td.title = text;
      }
      tr.appendChild(td);
    }
    fragment.appendChild(tr);
  }
  tbody.appendChild(fragment);
  table.appendChild(tbody);
  pane.appendChild(table);
}

// ---------- History ----------

function loadHistory() {
  try {
    const raw = localStorage.getItem(STORAGE_HISTORY_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    return parsed
      .filter((item) => item && typeof item === "object" && typeof item.sql === "string")
      .slice(0, MAX_HISTORY);
  } catch {
    return [];
  }
}

function saveHistory() {
  try {
    localStorage.setItem(STORAGE_HISTORY_KEY, JSON.stringify(state.history));
  } catch {
    // Ignore storage limits; history remains available for this page session.
  }
}

function addHistory(entry) {
  state.history.unshift(entry);
  if (state.history.length > MAX_HISTORY) {
    state.history.length = MAX_HISTORY;
  }
  saveHistory();
  renderHistory();
}

function renderHistory() {
  ui.historyCount.textContent = String(state.history.length);
  ui.historyList.replaceChildren();
  if (!state.history.length) {
    ui.historyList.appendChild(makeHint("暂无历史记录"));
    return;
  }

  for (const item of state.history) {
    const button = make("button", "history-item");
    button.type = "button";
    button.title = "点击载入到编辑器";

    const meta = make("div", "history-meta");
    const stateLabel = item.ok
      ? item.statementType === "exec"
        ? "执行成功"
        : "查询成功"
      : "执行失败";
    meta.appendChild(
      make("span", item.ok ? "history-state ok" : "history-state error", stateLabel),
    );
    meta.appendChild(make("span", "", formatTime(item.at)));
    if (item.ok && item.statementType === "exec") {
      meta.appendChild(make("span", "", `影响 ${formatNumber(item.affectedRows || 0)} 行`));
    } else if (item.ok) {
      meta.appendChild(
        make(
          "span",
          "",
          `${formatNumber(item.rowCount || 0)} 行${item.truncated ? "（截断）" : ""}`,
        ),
      );
    }
    if (item.ok && Number.isFinite(Number(item.durationMs))) {
      meta.appendChild(make("span", "", formatMs(item.durationMs)));
    }
    if (item.database) meta.appendChild(make("span", "", `库：${item.database}`));
    button.appendChild(meta);

    button.appendChild(make("div", "history-sql", truncate(item.sql, SQL_PREVIEW_LIMIT)));
    if (!item.ok && item.error) {
      button.appendChild(make("div", "history-error", truncate(item.error, SQL_PREVIEW_LIMIT)));
    }

    button.addEventListener("click", () => {
      if (suggestions) suggestions.hide();
      ui.editor.value = item.sql;
      if (item.database && Array.from(ui.queryDb.options).some((o) => o.value === item.database)) {
        ui.queryDb.value = item.database;
      }
      ui.editor.focus();
      const end = ui.editor.value.length;
      ui.editor.setSelectionRange(end, end);
      setStatus("已载入历史 SQL");
    });
    ui.historyList.appendChild(button);
  }
}

function clearHistory() {
  if (!state.history.length) return;
  if (!window.confirm("确定要清空全部历史记录吗？")) return;
  state.history = [];
  saveHistory();
  renderHistory();
  setStatus("历史记录已清空");
}

// ---------- CSV export ----------

function csvEscape(value) {
  if (value === null || value === undefined) return "";
  const text = String(value);
  if (/[",\r\n]/.test(text) || text.startsWith(" ") || text.endsWith(" ")) {
    return `"${text.replace(/"/g, '""')}"`;
  }
  return text;
}

function buildCSV(result) {
  const columns = Array.isArray(result.columns) ? result.columns : [];
  const rows = Array.isArray(result.rows) ? result.rows : [];
  const lines = [columns.map((col) => csvEscape(col.name)).join(",")];
  for (const row of rows) {
    lines.push(columns.map((_, index) => csvEscape(row[index])).join(","));
  }
  return lines.join("\r\n");
}

async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(text);
      return;
    } catch {
      // Fall through to the execCommand-based fallback.
    }
  }
  const helper = make("textarea", "clipboard-helper");
  helper.value = text;
  helper.setAttribute("readonly", "");
  document.body.appendChild(helper);
  helper.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } finally {
    helper.remove();
  }
  if (!ok) throw new Error("浏览器不支持复制到剪贴板");
}

async function copyResultCSV() {
  if (!hasResultColumns()) return;
  try {
    await copyText(buildCSV(state.lastResult));
    setStatus("已复制 CSV 到剪贴板", "ok");
  } catch (err) {
    setStatus(`复制失败：${err.message || err}`, "error");
  }
}

function downloadResultCSV() {
  if (!hasResultColumns()) return;
  try {
    const csv = buildCSV(state.lastResult);
    const blob = new Blob(["\uFEFF" + csv], { type: "text/csv;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = `query-${makeTimestamp()}.csv`;
    document.body.appendChild(link);
    link.click();
    link.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
    setStatus("已开始下载 CSV", "ok");
  } catch (err) {
    setStatus(`下载失败：${err.message || err}`, "error");
  }
}

// ---------- Wiring ----------

function bindEvents() {
  ui.toggleSidebarBtn.addEventListener("click", toggleSidebar);
  setupResultResizer();
  ui.newConnBtn.addEventListener("click", openConnectModal);
  ui.closeConnectModalBtn.addEventListener("click", closeConnectModal);
  ui.connectModal.addEventListener("click", (event) => {
    if (event.target === ui.connectModal) closeConnectModal();
  });
  ui.selectDbsBtn.addEventListener("click", openDbSelectModal);
  ui.closeDbModalBtn.addEventListener("click", closeDbSelectModal);
  ui.dbSelectModal.addEventListener("click", (event) => {
    if (event.target === ui.dbSelectModal) closeDbSelectModal();
  });
  document.addEventListener("keydown", (event) => {
    if (event.key !== "Escape") return;
    if (!ui.dbSelectModal.hidden) {
      event.preventDefault();
      closeDbSelectModal();
      return;
    }
    if (!ui.connectModal.hidden) {
      event.preventDefault();
      closeConnectModal();
    }
  });
  ui.connectForm.addEventListener("submit", handleConnect);
  ui.kind.addEventListener("change", handleKindChange);
  ui.togglePasswordBtn.addEventListener("click", togglePasswordVisibility);
  ui.profileSelect.addEventListener("change", handleProfileSelect);
  ui.deleteProfileBtn.addEventListener("click", handleDeleteProfile);
  ui.disconnectBtn.addEventListener("click", handleDisconnect);
  ui.refreshDbsBtn.addEventListener("click", refreshDatabases);
  ui.keyFilter.addEventListener("keydown", (event) => {
    if (event.key !== "Enter") return;
    event.preventDefault();
    refreshDatabases();
  });
  ui.runBtn.addEventListener("click", runQuery);
  ui.cancelBtn.addEventListener("click", cancelQuery);
  ui.editor.addEventListener("keydown", handleEditorKeydown);
  ui.editor.addEventListener("input", () => {
    if (suggestions) suggestions.handleInput();
  });
  ui.editor.addEventListener("blur", () => {
    if (suggestions) suggestions.handleBlur();
  });
  ui.editor.addEventListener("click", () => {
    if (suggestions) suggestions.handleClick();
  });
  ui.editor.addEventListener("scroll", () => {
    if (suggestions) suggestions.handleScroll();
  });
  window.addEventListener("resize", () => {
    if (suggestions) suggestions.handleResize();
  });
  ui.queryDb.addEventListener("change", () => {
    if (suggestions) suggestions.hide();
    prefetchTablesForCurrentDb();
  });
  ui.copyBtn.addEventListener("click", copyResultCSV);
  ui.downloadBtn.addEventListener("click", downloadResultCSV);
  ui.clearHistoryBtn.addEventListener("click", clearHistory);
  for (const tab of ui.tabs) {
    tab.addEventListener("click", () => switchTab(tab.dataset.tab));
  }
}

async function init() {
  state.history = loadHistory();
  renderHistory();
  const savedLayout = loadUILayout();
  applySidebarState(Boolean(savedLayout.sidebarCollapsed));
  const savedRatio = Number(savedLayout.resultRatio);
  applyResultRatio(Number.isFinite(savedRatio) && savedRatio > 0 ? savedRatio : 0.42);
  suggestions = createSqlSuggester({
    editor: ui.editor,
    mirror: ui.mirror,
    popup: ui.suggest,
    isConnected: () => Boolean(state.sessionId),
    getKind: () => state.kind,
    getDatabases: () => state.databases,
    getDefaultDatabase: () => state.defaultDatabase,
    getCurrentDatabase: () => ui.queryDb.value,
    peekTables,
    peekColumns,
    listCachedColumns,
    getTables,
    getColumns,
  });
  bindEvents();
  applyKindForm("mysql");
  updateControls();
  setStatus("");
  await restoreConnForm();
}

init();
