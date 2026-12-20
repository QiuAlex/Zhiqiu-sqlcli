// Lightweight SQL suggestion popup for the textarea editor.

const KIND_LABELS = {
  keyword: "关键字",
  command: "命令",
  database: "数据库",
  table: "表",
  column: "字段",
};

const KEYWORDS = [
  ["SELECT", "SELECT ", "查询数据"],
  ["FROM", "FROM ", "指定表"],
  ["WHERE", "WHERE ", "过滤条件"],
  ["AND", "AND ", "并且"],
  ["OR", "OR ", "或者"],
  ["NOT", "NOT ", "取反"],
  ["NULL", "NULL", "空值"],
  ["IS NULL", "IS NULL", "为空"],
  ["IS NOT NULL", "IS NOT NULL", "不为空"],
  ["IN", "IN ", "在集合内"],
  ["NOT IN", "NOT IN ", "不在集合内"],
  ["LIKE", "LIKE ", "模糊匹配"],
  ["BETWEEN", "BETWEEN ", "范围匹配"],
  ["ORDER BY", "ORDER BY ", "排序"],
  ["GROUP BY", "GROUP BY ", "分组"],
  ["HAVING", "HAVING ", "分组过滤"],
  ["LIMIT", "LIMIT ", "限制行数"],
  ["OFFSET", "OFFSET ", "跳过行数"],
  ["JOIN", "JOIN ", "连接表"],
  ["LEFT JOIN", "LEFT JOIN ", "左连接"],
  ["RIGHT JOIN", "RIGHT JOIN ", "右连接"],
  ["INNER JOIN", "INNER JOIN ", "内连接"],
  ["ON", "ON ", "连接条件"],
  ["AS", "AS ", "别名"],
  ["DISTINCT", "DISTINCT ", "去重"],
  ["UNION", "UNION ", "合并结果"],
  ["UNION ALL", "UNION ALL ", "合并并保留重复"],
  ["INSERT INTO", "INSERT INTO ", "插入数据"],
  ["VALUES", "VALUES ", "插入值"],
  ["UPDATE", "UPDATE ", "更新数据"],
  ["SET", "SET ", "赋值"],
  ["DELETE FROM", "DELETE FROM ", "删除数据"],
  ["CREATE TABLE", "CREATE TABLE ", "建表"],
  ["ALTER TABLE", "ALTER TABLE ", "修改表"],
  ["DROP TABLE", "DROP TABLE ", "删除表"],
  ["CREATE DATABASE", "CREATE DATABASE ", "建库"],
  ["SHOW DATABASES", "SHOW DATABASES", "显示数据库"],
  ["SHOW TABLES", "SHOW TABLES", "显示表"],
  ["DESCRIBE", "DESCRIBE ", "查看表结构"],
  ["EXPLAIN", "EXPLAIN ", "查看执行计划"],
  ["WITH", "WITH ", "CTE"],
  ["CASE", "CASE ", "条件表达式"],
  ["WHEN", "WHEN ", "条件分支"],
  ["THEN", "THEN ", "结果"],
  ["ELSE", "ELSE ", "否则"],
  ["END", "END", "结束"],
  ["EXISTS", "EXISTS ", "子查询存在"],
  ["ASC", "ASC", "升序"],
  ["DESC", "DESC", "降序"],
  ["PRIMARY KEY", "PRIMARY KEY ", "主键"],
  ["AUTO_INCREMENT", "AUTO_INCREMENT ", "自增"],
  ["DEFAULT", "DEFAULT ", "默认值"],
  ["COUNT(*)", "COUNT(*)", "计数"],
  ["SUM()", "SUM()", "求和"],
  ["AVG()", "AVG()", "平均值"],
  ["NOW()", "NOW()", "当前时间"],
  ["CURRENT_TIMESTAMP", "CURRENT_TIMESTAMP", "当前时间戳"],
].map(([label, insert, detail]) => ({ label, insert, detail, kind: "keyword" }));

const REDIS_COMMANDS = [
  ["GET", "GET ", "读取字符串值"],
  ["SET", "SET ", "写入字符串值"],
  ["SETEX", "SETEX ", "写入带过期时间的值"],
  ["SETNX", "SETNX ", "键不存在时写入"],
  ["MGET", "MGET ", "批量读取"],
  ["MSET", "MSET ", "批量写入"],
  ["DEL", "DEL ", "删除键"],
  ["EXISTS", "EXISTS ", "键是否存在"],
  ["EXPIRE", "EXPIRE ", "设置过期时间"],
  ["TTL", "TTL ", "剩余过期时间"],
  ["PTTL", "PTTL ", "剩余过期时间（毫秒）"],
  ["TYPE", "TYPE ", "键的类型"],
  ["KEYS", "KEYS ", "按模式查找键"],
  ["SCAN", "SCAN ", "游标遍历键"],
  ["INCR", "INCR ", "自增"],
  ["DECR", "DECR ", "自减"],
  ["APPEND", "APPEND ", "追加字符串"],
  ["STRLEN", "STRLEN ", "字符串长度"],
  ["GETRANGE", "GETRANGE ", "截取字符串"],
  ["HGET", "HGET ", "读取 Hash 字段"],
  ["HSET", "HSET ", "写入 Hash 字段"],
  ["HMGET", "HMGET ", "批量读取 Hash 字段"],
  ["HGETALL", "HGETALL ", "读取全部 Hash 字段"],
  ["HDEL", "HDEL ", "删除 Hash 字段"],
  ["HKEYS", "HKEYS ", "全部 Hash 字段名"],
  ["HVALS", "HVALS ", "全部 Hash 字段值"],
  ["HLEN", "HLEN ", "Hash 字段数量"],
  ["HSCAN", "HSCAN ", "游标遍历 Hash"],
  ["LPUSH", "LPUSH ", "左侧入队"],
  ["RPUSH", "RPUSH ", "右侧入队"],
  ["LPOP", "LPOP ", "左侧出队"],
  ["RPOP", "RPOP ", "右侧出队"],
  ["LRANGE", "LRANGE ", "读取列表区间"],
  ["LLEN", "LLEN ", "列表长度"],
  ["SADD", "SADD ", "添加集合成员"],
  ["SREM", "SREM ", "移除集合成员"],
  ["SMEMBERS", "SMEMBERS ", "全部集合成员"],
  ["SISMEMBER", "SISMEMBER ", "是否为集合成员"],
  ["SCARD", "SCARD ", "集合大小"],
  ["ZADD", "ZADD ", "添加有序集合成员"],
  ["ZREM", "ZREM ", "移除有序集合成员"],
  ["ZSCORE", "ZSCORE ", "成员分值"],
  ["ZRANGE", "ZRANGE ", "按排名读取有序集合"],
  ["ZREVRANGE", "ZREVRANGE ", "按排名倒序读取"],
  ["ZRANGEBYSCORE", "ZRANGEBYSCORE ", "按分值读取"],
  ["ZCARD", "ZCARD ", "有序集合大小"],
  ["ZSCAN", "ZSCAN ", "游标遍历有序集合"],
  ["XADD", "XADD ", "追加 Stream 消息"],
  ["XLEN", "XLEN ", "Stream 长度"],
  ["XRANGE", "XRANGE ", "读取 Stream 区间"],
  ["XREVRANGE", "XREVRANGE ", "倒序读取 Stream"],
  ["DBSIZE", "DBSIZE", "当前 DB 键数量"],
  ["FLUSHDB", "FLUSHDB", "清空当前 DB"],
  ["INFO", "INFO", "服务器信息"],
  ["PING", "PING", "连通性检查"],
  ["TIME", "TIME", "服务器时间"],
  ["CONFIG", "CONFIG ", "配置查询"],
  ["CLIENT", "CLIENT ", "客户端信息"],
  ["MONITOR", "MONITOR", "实时命令监视"],
  ["EVAL", "EVAL ", "执行 Lua 脚本"],
  ["PUBLISH", "PUBLISH ", "发布消息"],
  ["MULTI", "MULTI", "开启事务"],
  ["EXEC", "EXEC", "提交事务"],
  ["DISCARD", "DISCARD", "放弃事务"],
].map(([label, insert, detail]) => ({ label, insert, detail, kind: "command" }));

const RESERVED_ALIASES = new Set([
  "WHERE",
  "ON",
  "JOIN",
  "LEFT",
  "RIGHT",
  "INNER",
  "OUTER",
  "CROSS",
  "GROUP",
  "ORDER",
  "HAVING",
  "LIMIT",
  "OFFSET",
  "UNION",
  "SET",
  "VALUES",
  "USING",
  "FOR",
  "LOCK",
  "WINDOW",
  "RETURNING",
  "AS",
  "AND",
  "OR",
  "SELECT",
  "FROM",
  "INTO",
  "UPDATE",
  "DELETE",
  "INSERT",
  "PARTITION",
  "STRAIGHT_JOIN",
  "NATURAL",
  "FULL",
  "LATERAL",
]);

// Matches table references and optional aliases in FROM/JOIN/UPDATE/INTO clauses.
const TABLE_REF_PATTERN =
  /\b(?:from|join|update|into)\s+(?:(?:`([^`]+)`|([A-Za-z_][\w$]*))\.)?(?:`([^`]+)`|([A-Za-z_][\w$]*))(?:\s+(?:as\s+)?(?:`([^`]+)`|([A-Za-z_][\w$]*)))?/gi;

const MAX_SUGGESTIONS = 12;

function quoteIdentifier(name) {
  return "`" + String(name).replace(/`/g, "``") + "`";
}

function isInsideStringOrComment(text) {
  let mode = "normal";
  for (let i = 0; i < text.length; i += 1) {
    const ch = text[i];
    const next = text[i + 1];
    switch (mode) {
      case "normal":
        if (ch === "'") mode = "single";
        else if (ch === '"') mode = "double";
        else if (ch === "#") mode = "line";
        else if (ch === "-" && next === "-") {
          mode = "line";
          i += 1;
        } else if (ch === "/" && next === "*") {
          mode = "block";
          i += 1;
        }
        break;
      case "single":
        if (ch === "\\") i += 1;
        else if (ch === "'") {
          if (text[i + 1] === "'") i += 1;
          else mode = "normal";
        }
        break;
      case "double":
        if (ch === "\\") i += 1;
        else if (ch === '"') {
          if (text[i + 1] === '"') i += 1;
          else mode = "normal";
        }
        break;
      case "line":
        if (ch === "\n") mode = "normal";
        break;
      case "block":
        if (ch === "*" && next === "/") {
          mode = "normal";
          i += 1;
        }
        break;
      default:
        break;
    }
  }
  return mode === "single" || mode === "double" || mode === "line" || mode === "block";
}

function extractTableReferences(sql) {
  const refs = [];
  TABLE_REF_PATTERN.lastIndex = 0;
  let match;
  while ((match = TABLE_REF_PATTERN.exec(sql)) !== null) {
    const db = match[1] || match[2] || "";
    const table = match[3] || match[4] || "";
    let alias = match[5] || match[6] || "";
    if (alias && RESERVED_ALIASES.has(alias.toUpperCase())) alias = "";
    if (table) refs.push({ db, table, alias });
  }
  return refs;
}

export function createSqlSuggester(options) {
  const {
    editor,
    mirror,
    popup,
    isConnected,
    getKind,
    getDatabases,
    getDefaultDatabase,
    getCurrentDatabase,
    peekTables,
    peekColumns,
    listCachedColumns,
    getTables,
    getColumns,
  } = options;

  const view = {
    visible: false,
    items: [],
    index: 0,
    tokenStart: 0,
    tokenEnd: 0,
    elements: [],
    ctx: null,
  };

  function hide() {
    view.visible = false;
    view.items = [];
    view.index = 0;
    view.elements = [];
    view.ctx = null;
    if (!popup.hidden) popup.hidden = true;
    if (popup.childElementCount) popup.replaceChildren();
  }

  function parseContext(before, caret) {
    const dotMatch =
      /(?:^|[^\w$])(?:`([^`]+)`|([A-Za-z_][\w$]*))\.(?:`([^`]*)`?|([A-Za-z_][\w$]*))?$/.exec(before);
    if (dotMatch) {
      const qualifier = dotMatch[1] || dotMatch[2] || "";
      const token = dotMatch[3] || dotMatch[4] || "";
      return { qualifier, token, tokenStart: caret - token.length, tableContext: false };
    }
    const wordMatch = /[A-Za-z_][A-Za-z0-9_$]*$/.exec(before);
    const token = wordMatch ? wordMatch[0] : "";
    const tokenStart = caret - token.length;
    const prefix = before.slice(0, tokenStart);
    const tableContext = /(?:^|[^\w$])(?:from|join|update|into|table)\s+$/i.test(prefix);
    return { qualifier: null, token, tokenStart, tableContext };
  }

  function refreshForContext(ctx) {
    if (view.ctx !== ctx) return;
    if (document.activeElement !== editor) return;
    if (editor.selectionStart !== ctx.caret || editor.selectionEnd !== ctx.caret) return;
    if (editor.value.slice(0, ctx.caret) !== ctx.before) return;
    update(ctx.force);
  }

  function fetchTablesThen(db, ctx) {
    Promise.resolve(getTables(db))
      .then(() => refreshForContext(ctx))
      .catch(() => {});
  }

  function fetchColumnsThen(db, table, ctx) {
    Promise.resolve(getColumns(db, table))
      .then(() => refreshForContext(ctx))
      .catch(() => {});
  }

  function tableSuggestion(table) {
    return {
      label: table.name,
      insert: quoteIdentifier(table.name),
      kind: "table",
      detail: table.type === "VIEW" ? "视图" : table.comment || "表",
    };
  }

  function columnSuggestion(column) {
    return {
      label: column.name,
      insert: quoteIdentifier(column.name),
      kind: "column",
      detail: column.type || "字段",
    };
  }

  function resolveTableQualifier(qualifier) {
    const qLower = qualifier.toLowerCase();
    const currentDb = getCurrentDatabase() || getDefaultDatabase();
    for (const ref of extractTableReferences(editor.value)) {
      const matchesAlias = ref.alias && ref.alias.toLowerCase() === qLower;
      const matchesTable = ref.table.toLowerCase() === qLower;
      if (!matchesAlias && !matchesTable) continue;
      const db = ref.db || currentDb;
      if (!db) return null;
      return { db, table: ref.table };
    }
    if (!currentDb) return null;
    const tables = peekTables(currentDb);
    if (tables) {
      const found = tables.find((table) => table.name.toLowerCase() === qLower);
      return found ? { db: currentDb, table: found.name } : null;
    }
    return { db: currentDb, table: null };
  }

  function buildRedisCandidates(ctx) {
    if (ctx.qualifier) return [];
    // Only complete the command name at the start of the input.
    if (editor.value.slice(0, ctx.tokenStart).trim() !== "") return [];
    const tokenLower = ctx.token.toLowerCase();
    return REDIS_COMMANDS.filter(
      (item) => !tokenLower || item.label.toLowerCase().startsWith(tokenLower),
    ).slice(0, MAX_SUGGESTIONS);
  }

  function buildQualifiedCandidates(ctx) {
    const tokenLower = ctx.token.toLowerCase();
    const matches = (name) => !tokenLower || String(name).toLowerCase().startsWith(tokenLower);
    const qualifier = ctx.qualifier;

    const dbName = getDatabases().find((name) => name.toLowerCase() === qualifier.toLowerCase());
    if (dbName) {
      const tables = peekTables(dbName);
      if (!tables) {
        fetchTablesThen(dbName, ctx);
        return [];
      }
      return tables
        .filter((table) => matches(table.name))
        .map(tableSuggestion)
        .slice(0, MAX_SUGGESTIONS);
    }

    const target = resolveTableQualifier(qualifier);
    if (!target) return [];
    if (target.table === null) {
      fetchTablesThen(target.db, ctx);
      return [];
    }
    const columns = peekColumns(target.db, target.table);
    if (!columns) {
      fetchColumnsThen(target.db, target.table, ctx);
      return [];
    }
    return columns
      .filter((column) => matches(column.name))
      .map(columnSuggestion)
      .slice(0, MAX_SUGGESTIONS);
  }

  function buildCandidates(ctx, force) {
    if (typeof getKind === "function" && getKind() === "redis") {
      return buildRedisCandidates(ctx);
    }
    if (ctx.qualifier) return buildQualifiedCandidates(ctx);

    const tokenLower = ctx.token.toLowerCase();
    const matches = (name) => !tokenLower || String(name).toLowerCase().startsWith(tokenLower);
    const currentDb = getCurrentDatabase() || getDefaultDatabase();

    let tables = currentDb ? peekTables(currentDb) : null;
    if (currentDb && !tables) {
      fetchTablesThen(currentDb, ctx);
      tables = null;
    }

    const keywordItems = KEYWORDS.filter((item) => matches(item.label));
    const databaseItems = getDatabases()
      .filter((name) => matches(name))
      .map((name) => ({
        label: name,
        insert: quoteIdentifier(name),
        kind: "database",
        detail: "数据库",
      }));
    const tableItems = (tables || []).filter((table) => matches(table.name)).map(tableSuggestion);
    const columnItems = [];
    if (!force) {
      const sqlLower = editor.value.toLowerCase();
      for (const entry of listCachedColumns()) {
        if (currentDb && entry.db !== currentDb) continue;
        if (!sqlLower.includes(entry.table.toLowerCase())) continue;
        for (const column of entry.columns) {
          if (matches(column.name)) columnItems.push(columnSuggestion(column));
        }
      }
    }

    const ordered = [];
    const pushAll = (items) => {
      for (const item of items) ordered.push(item);
    };
    if (ctx.tableContext) {
      pushAll(tableItems);
      pushAll(databaseItems);
      pushAll(keywordItems);
      pushAll(columnItems);
    } else {
      pushAll(keywordItems);
      pushAll(tableItems);
      pushAll(columnItems);
      pushAll(databaseItems);
    }

    const unique = [];
    const seen = new Set();
    for (const item of ordered) {
      const key = `${item.kind}\u0000${item.label}`;
      if (seen.has(key)) continue;
      seen.add(key);
      unique.push(item);
      if (unique.length >= MAX_SUGGESTIONS) break;
    }
    return unique;
  }

  function scrollActiveIntoView() {
    const active = view.elements[view.index];
    if (active) active.scrollIntoView({ block: "nearest" });
  }

  function setActive(index) {
    if (!view.items.length) return;
    const count = view.items.length;
    view.index = ((index % count) + count) % count;
    view.elements.forEach((element, i) => {
      const active = i === view.index;
      element.classList.toggle("active", active);
      element.setAttribute("aria-selected", active ? "true" : "false");
    });
    scrollActiveIntoView();
  }

  function position() {
    if (popup.hidden) return;
    const caret = editor.selectionStart;
    const value = editor.value;
    mirror.textContent = value.slice(0, caret);
    const marker = document.createElement("span");
    marker.textContent = value.slice(caret) || "\u200b";
    mirror.appendChild(marker);

    const wrapRect = editor.parentElement.getBoundingClientRect();
    const markerRect = marker.getBoundingClientRect();
    const computed = window.getComputedStyle(editor);
    const lineHeight = parseFloat(computed.lineHeight) || 21;
    const popupWidth = popup.offsetWidth || 260;
    const popupHeight = popup.offsetHeight || 200;

    let left = markerRect.left - wrapRect.left - editor.scrollLeft;
    let top = markerRect.top - wrapRect.top - editor.scrollTop + lineHeight;
    const maxLeft = Math.max(4, wrapRect.width - popupWidth - 8);
    left = Math.min(Math.max(4, left), maxLeft);
    if (top + popupHeight > editor.clientHeight - 4) {
      top = Math.max(4, top - lineHeight - popupHeight - 2);
    }
    popup.style.left = `${left}px`;
    popup.style.top = `${top}px`;
  }

  function render() {
    popup.replaceChildren();
    view.elements = view.items.map((item, index) => {
      const row = document.createElement("button");
      row.type = "button";
      row.className = "suggest-item" + (index === view.index ? " active" : "");
      row.dataset.kind = item.kind;
      row.setAttribute("role", "option");
      row.setAttribute("aria-selected", index === view.index ? "true" : "false");

      const label = document.createElement("span");
      label.className = "suggest-label";
      label.textContent = item.label;
      const kind = document.createElement("span");
      kind.className = "suggest-kind";
      kind.textContent = KIND_LABELS[item.kind] || "";
      row.append(label, kind);
      if (item.detail) {
        const detail = document.createElement("span");
        detail.className = "suggest-detail";
        detail.textContent = item.detail;
        row.append(detail);
      }
      row.addEventListener("mousedown", (event) => {
        event.preventDefault();
        accept(index);
      });
      popup.appendChild(row);
      return row;
    });
    popup.hidden = false;
    position();
    scrollActiveIntoView();
  }

  function accept(index = view.index) {
    const item = view.items[index];
    if (!item) return false;
    const value = editor.value;
    const start = view.tokenStart;
    const end = view.tokenEnd;
    editor.value = value.slice(0, start) + item.insert + value.slice(end);
    const caret = start + item.insert.length;
    editor.setSelectionRange(caret, caret);
    hide();
    editor.focus();
    return true;
  }

  function update(force) {
    if (!isConnected() || editor.disabled) {
      hide();
      return;
    }
    const value = editor.value;
    const caret = editor.selectionStart;
    if (editor.selectionEnd !== caret) {
      hide();
      return;
    }
    const before = value.slice(0, caret);
    if (isInsideStringOrComment(before)) {
      hide();
      return;
    }
    const parsed = parseContext(before, caret);
    if (!parsed.qualifier && !parsed.token && !force) {
      hide();
      return;
    }
    const ctx = {
      before,
      caret,
      token: parsed.token,
      tokenStart: parsed.tokenStart,
      tokenEnd: caret,
      qualifier: parsed.qualifier,
      tableContext: parsed.tableContext,
      force,
    };
    view.ctx = ctx;
    const items = buildCandidates(ctx, force);
    if (!items.length) {
      view.visible = false;
      view.items = [];
      view.index = 0;
      view.elements = [];
      if (!popup.hidden) popup.hidden = true;
      if (popup.childElementCount) popup.replaceChildren();
      return;
    }
    view.items = items;
    view.index = 0;
    view.tokenStart = ctx.tokenStart;
    view.tokenEnd = ctx.tokenEnd;
    view.visible = true;
    render();
  }

  function handleKeydown(event) {
    if (!view.visible) return false;
    switch (event.key) {
      case "ArrowDown":
        event.preventDefault();
        setActive(view.index + 1);
        return true;
      case "ArrowUp":
        event.preventDefault();
        setActive(view.index - 1);
        return true;
      case "Enter":
        if (event.shiftKey || event.ctrlKey || event.metaKey || event.altKey) return false;
        event.preventDefault();
        accept();
        return true;
      case "Tab":
        if (event.shiftKey || event.ctrlKey || event.metaKey || event.altKey) return false;
        event.preventDefault();
        accept();
        return true;
      case "Escape":
        event.preventDefault();
        hide();
        return true;
      case "ArrowLeft":
      case "ArrowRight":
      case "Home":
      case "End":
        hide();
        return false;
      default:
        return false;
    }
  }

  return {
    hide,
    invalidate: hide,
    trigger: () => update(true),
    handleInput: () => update(false),
    handleBlur: hide,
    handleClick: hide,
    handleScroll: hide,
    handleResize: () => {
      if (view.visible) position();
    },
    handleKeydown,
  };
}
