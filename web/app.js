// sqlclient frontend: a dependency-free ES module driving the JSON API.
import { createSqlSuggester } from "./suggest.js";

const STORAGE_CONN_KEY = "sqlclient.connection.v1";
const CONNECT_TIMEOUT_MS = 15000;
const STORAGE_HISTORY_KEY = "sqlclient.history.v1";
const MAX_HISTORY = 50;
const SQL_PREVIEW_LIMIT = 180;

const $ = (id) => document.getElementById(id);

const ui = {
  serverInfo: $("server-info"),
  connectForm: $("connect-form"),
  connectBtn: $("connect-btn"),
  connectError: $("connect-error"),
  host: $("conn-host"),
  port: $("conn-port"),
  user: $("conn-user"),
  password: $("conn-password"),
  database: $("conn-database"),
  tls: $("conn-tls"),
  disconnectBtn: $("disconnect-btn"),
  refreshDbsBtn: $("refresh-dbs-btn"),
  dbTree: $("db-tree"),
  queryDb: $("query-db"),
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
  serverVersion: "",
  defaultDatabase: "",
  databases: [],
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

function prefetchTablesForCurrentDb() {
  if (!state.sessionId) return;
  const dbName = ui.queryDb.value || state.defaultDatabase;
  if (!dbName) return;
  getTables(dbName).catch(() => {});
}

// ---------- Connection form persistence (never stores the password) ----------

function restoreConnForm() {
  try {
    const raw = localStorage.getItem(STORAGE_CONN_KEY);
    if (!raw) return;
    const saved = JSON.parse(raw);
    if (!saved || typeof saved !== "object") return;
    if (typeof saved.host === "string") ui.host.value = saved.host;
    if (Number.isFinite(saved.port) && saved.port > 0) ui.port.value = String(saved.port);
    if (typeof saved.user === "string") ui.user.value = saved.user;
    if (typeof saved.database === "string") ui.database.value = saved.database;
    if (typeof saved.tls === "string" && Array.from(ui.tls.options).some((o) => o.value === saved.tls)) {
      ui.tls.value = saved.tls;
    }
  } catch {
    // Ignore malformed or inaccessible storage and keep the defaults.
  }
}

function saveConnForm(values) {
  try {
    localStorage.setItem(STORAGE_CONN_KEY, JSON.stringify(values));
  } catch {
    // Storage can be full or blocked; connecting still works.
  }
}

// ---------- Controls ----------

function hasResultColumns() {
  return Boolean(state.lastResult && Array.isArray(state.lastResult.columns) && state.lastResult.columns.length > 0);
}

function updateControls() {
  const connected = Boolean(state.sessionId);
  ui.connectBtn.disabled = state.connecting || state.busy;
  ui.connectBtn.textContent = state.connecting ? "连接中…" : "连接";
  ui.disconnectBtn.disabled = !connected || state.busy;
  ui.refreshDbsBtn.disabled = !connected || state.busy;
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

function markDisconnected() {
  clearMetadataCaches();
  if (suggestions) suggestions.invalidate();
  state.sessionId = null;
  state.serverVersion = "";
  state.defaultDatabase = "";
  state.databases = [];
  state.lastResult = null;
  ui.serverInfo.textContent = "未连接";
  ui.serverInfo.removeAttribute("title");
  setTreeHint("连接后显示数据库");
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

async function handleConnect(event) {
  if (event) event.preventDefault();
  if (state.connecting || state.busy) return;

  showConnectError("");
  const host = ui.host.value.trim() || "127.0.0.1";
  const port = Number(ui.port.value);
  const user = ui.user.value.trim();
  const password = ui.password.value;
  const database = ui.database.value.trim();
  const tls = ui.tls.value;

  if (!user) {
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

  saveConnForm({ host, port, user, database, tls });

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
      json: { host, port, user, password, database, tls },
      signal: controller.signal,
    });
    window.clearTimeout(timeout);
    state.sessionId = info.sessionId;
    state.serverVersion = info.serverVersion || "";
    state.defaultDatabase = info.database || "";
    ui.serverInfo.textContent = `已连接 · MySQL ${state.serverVersion || "未知版本"}`;
    ui.serverInfo.title = ui.serverInfo.textContent;
    setStatus("已连接");
    state.connecting = false;
    updateControls();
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
  setStatus("已断开");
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
  for (const dbName of state.databases) {
    ui.dbTree.appendChild(createDbNode(dbName));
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

async function loadTablesForNode(dbName, container, loadState) {
  const sid = state.sessionId;
  if (!sid) return;
  loadState.loading = true;
  container.replaceChildren(makeHint("加载表…"));
  try {
    const tables = await getTables(dbName);
    if (state.sessionId !== sid) return;
    loadState.loaded = true;
    renderTables(container, dbName, tables);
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

function renderTables(container, dbName, tables) {
  container.replaceChildren();
  if (!tables.length) {
    container.appendChild(makeHint("没有表或视图"));
    return;
  }
  for (const table of tables) {
    container.appendChild(createTableNode(container, dbName, table));
  }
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

  const columnsBox = make("div", "columns-list");
  columnsBox.hidden = true;
  let columnsLoaded = false;
  let columnsLoading = false;

  button.addEventListener("click", async () => {
    container.querySelectorAll(".table-row.selected").forEach((n) => n.classList.remove("selected"));
    row.classList.add("selected");
    insertPreview(dbName, table.name);
    columnsBox.hidden = false;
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
    setStatus("请输入 SQL", "error");
    renderMessage({ kind: "error", title: "无法执行", lines: ["SQL 不能为空。"] });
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
      title: result.statementType === "exec" ? "执行成功" : "查询成功",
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

function renderResult(result) {
  const pane = ui.panes.result;
  pane.replaceChildren();

  if (!result) {
    pane.appendChild(makeHint("执行查询后在此显示结果"));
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
        td.textContent = text;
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
  ui.connectForm.addEventListener("submit", handleConnect);
  ui.disconnectBtn.addEventListener("click", handleDisconnect);
  ui.refreshDbsBtn.addEventListener("click", refreshDatabases);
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

function init() {
  restoreConnForm();
  state.history = loadHistory();
  renderHistory();
  suggestions = createSqlSuggester({
    editor: ui.editor,
    mirror: ui.mirror,
    popup: ui.suggest,
    isConnected: () => Boolean(state.sessionId),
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
  updateControls();
  setStatus("未连接");
}

init();
