# sqlclient 技术设计

## 1. 目标与范围

`sqlclient` 是一个本机单用户的 MySQL Web 客户端：Go 进程提供 HTTP 服务和内嵌的浏览器界面，用户在页面中填写 MySQL 连接信息、浏览库表结构、编辑并执行 SQL、查看结果与历史。

范围内：

- 连接 MySQL（TCP，可选数据库，可选 TLS 模式），断开后关闭连接池。
- 左侧对象树：数据库 → 表/视图 → 字段（按需加载）。
- SQL 编辑与执行：单条语句、支持执行选中文本、超时、浏览器端取消、最大行数截断。
- 结果展示：列名与类型、表格、`NULL` 与二进制值可辨识、耗时、影响行数。
- 浏览器本地历史、复制结果、导出 CSV（UTF-8 BOM）。
- 可选只读模式与 HTTP Basic Auth；默认只监听回环地址。

不在范围内（第一版）：

- 多语句批量执行、事务管理界面、结果集编辑、存储过程多结果集、SSH 隧道、持久化保存密码或服务端连接配置、多用户与权限系统、DDL 可视化设计器。

## 2. 技术选型

- 语言：Go 1.26，标准库 `net/http`（Go 1.22+ 方法/路径模式路由）。
- MySQL 驱动：`github.com/go-sql-driver/mysql`（`database/sql` 连接池、`QueryContext`、`ExecContext`、上下文取消）。
- 前端：原生 HTML/CSS/ES Module JavaScript，`go:embed` 内嵌，无 Node 构建、无 CDN、无外部网络依赖。
- 持久化：服务端只在内存保存会话；浏览器只用 `localStorage` 保存非敏感连接参数、界面偏好和历史 SQL，密码从不落盘。

性能说明：该工具的瓶颈是 MySQL 执行、网络往返与浏览器渲染，Go 后端开销很小；不引入 Rust 等更高复杂度技术栈。

## 3. 目录结构

```
cmd/sqlclient/          程序入口：参数解析、依赖装配、优雅退出
internal/mysqlx/        MySQL 核心层
  config.go             连接配置、DSN 构造与校验
  types.go              SessionInfo、ColumnMeta、QueryRequest/QueryResult 等
  manager.go            会话管理器、连接池工厂、空闲回收
  session.go            会话生命周期与按数据库连接池
  metadata.go           databases / tables / columns 查询
  query.go              语句分类、只读判断、查询与写操作执行
  convert.go            结果值转换
internal/httpapi/       HTTP 层
  server.go             配置、路由与 Handler 装配
  middleware.go         安全响应头、跨源检查、Content-Type、Basic Auth、恢复
  respond.go            统一 JSON 响应与错误映射
  connections.go        connect / disconnect
  metadata.go           元数据接口
  query.go              查询接口与超时
web/                    内嵌前端（embed.go、index.html、styles.css、app.js、suggest.js）
docs/                   技术设计文档
```

## 4. 连接与 DSN

- 使用 `mysql.NewConfig()` 构造配置，不拼接字符串 DSN。
- 固定 `utf8mb4`（`Collation = "utf8mb4_general_ci"`），`MultiStatements = false`，`ParseTime = false`（时间等值按原始文本返回，避免时区改写），启用 `AllowNativePasswords`、`CheckConnLiveness`，`DialTimeout = 10s`、`WriteTimeout = 10s`。
- TLS 模式：`preferred`（默认，能加密则加密，否则回退明文）、`false`、`true`、`skip-verify`；其他值拒绝。
- 每个会话在内存中保存带密码的 `ConnConfig`（绝不序列化、不写日志），按需用它构造 `mysql.Config`。查询某个数据库时，会话按数据库名维护独立连接池（DSN 的 `DBName` 即目标库），避免在共享连接上执行 `USE` 导致连接池状态串库。未指定数据库时使用连接时确定的默认池。
- 每个池 `SetMaxOpenConns(4)`、`SetMaxIdleConns(2)`、`ConnMaxIdleTime = 5m`、`ConnMaxLifetime = 30m`；每个会话最多 16 个按数据库划分的额外连接池。会话断开或空闲回收时关闭全部池。

## 5. 会话管理

- `POST /api/connect` 创建随机会话 ID（crypto/rand，128 bit），保存到 `Manager` 内存映射。
- 连接阶段使用带超时的 `PingContext` 验证；失败不保留会话。
- 会话上限 `-max-sessions`，超出返回 429。
- 每次访问更新 `lastUsed`（原子时间戳）；后台回收器按 `min(-session-idle, 1m)` 且不短于 1s 的间隔调用 `CloseIdle`，关闭空闲超过 `-session-idle` 的会话。
- 进程优雅退出与 `Manager.CloseAll` 会关闭全部会话。
- 密码仅存在于内存的会话配置中，不写日志、不在任何 JSON 响应中返回。

## 6. SQL 执行

1. 去除 SQL 开头的空白与注释（`-- `、`#`、`/* ... */`），读取首个关键字并转大写。
2. 只读模式（`-read-only`）下仅放行 `SELECT`、`SHOW`、`DESCRIBE`、`DESC`、`EXPLAIN`、`WITH`、`TABLE`、`VALUES`；其余返回 403。这是辅助保护，不是安全边界，真正的权限控制依赖 MySQL 账号授权。
3. 查询类关键字走 `QueryContext`，其余走 `ExecContext`。默认只支持单条语句（驱动的 `MultiStatements=false`）。
4. 查询读取最多 `-max-rows` 行，再多探测一行以设置 `truncated=true`，随后关闭结果集；驱动流式读取，不会一次性加载全部行。
5. 执行前后使用请求上下文控制超时（`-query-timeout`）；浏览器通过 `AbortController` 中止 `fetch`，HTTP 请求上下文被取消，驱动取消底层查询。
6. 返回结果包含列元数据、行（所有非空值统一转为字符串，避免浏览器 JavaScript 丢失 `BIGINT`/`DECIMAL` 精度）、行数、是否截断、影响行数、`lastInsertId`、耗时与语句类型。
7. 值转换：`NULL` → `null`；合法 UTF-8 字节 → 字符串；非法 UTF-8 二进制 → `0x` 十六进制；其他类型转字符串。
8. 错误映射：MySQL 错误返回 `400`、`code="mysql_error"`、`mysqlCode` 与 `message`；校验失败 `400`、只读拦截 `403`、会话不存在 `404`、会话过多 `429`、请求体过大 `413`、SQL 过长 `413`、查询超时 `504`、客户端取消 `499`；非 MySQL 服务端错误的连接失败（如拒绝连接）返回 `502`、`code="connect_failed"`。

## 7. HTTP API

所有请求与响应使用 UTF-8 JSON（静态资源除外）。错误格式统一为：

```json
{"error":{"code":"mysql_error","message":"...","mysqlCode":1064}}
```

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/health` | 健康检查，返回 `{"status":"ok"}` |
| POST | `/api/connect` | 请求 `{host,port,user,password,database,tls}`；返回 `{sessionId,serverVersion,database}` |
| DELETE | `/api/sessions/{sid}` | 断开会话并关闭连接池，返回 204 |
| GET | `/api/sessions/{sid}/databases` | 返回 `{databases:[...]}` |
| GET | `/api/sessions/{sid}/databases/{db}/tables` | 返回 `{tables:[{name,type,comment}]}` |
| GET | `/api/sessions/{sid}/databases/{db}/tables/{table}/columns` | 返回 `{columns:[{name,type,nullable,key,default,extra,comment}]}` |
| POST | `/api/sessions/{sid}/query` | 请求 `{sql,database}`；返回查询结果（见第 6 节） |

校验：`host`（默认 `127.0.0.1`，拒绝空白与路径字符）、`port`（默认 3306，1–65535）、`user` 必填、`tls` 仅允许四种模式；请求体上限 1 MiB，只接受单个 JSON 对象且拒绝未知字段；SQL 长度上限 256 KiB；数据库名、表名必填且长度受限；元数据查询全部使用占位符参数，不拼接用户输入。

## 8. 安全设计

- 默认监听 `127.0.0.1:8080`；监听非回环地址且未配置 `-auth` 时启动告警。
- `-auth user:password` 可选启用 HTTP Basic Auth，覆盖 API 与界面。
- 浏览器跨源防护：不存在任何 CORS 允许头；API 请求若携带 `Origin` 且主机与 `Host` 不一致，或 `Sec-Fetch-Site: cross-site`，则返回 403；`POST` 的 `Content-Type` 必须为 `application/json`。会话 ID 不放在 Cookie 中，不依赖 Cookie 鉴权。
- 响应头：`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer`、`Cache-Control: no-store` 与严格的 `Content-Security-Policy`（`default-src 'self'`，禁止外部资源与内联脚本/样式）。
- 可选 `-auth` 使用常量时间比较校验 Basic Auth；`WWW-Authenticate` 带 UTF-8 声明。
- 请求 panic 由最外层恢复中间件捕获，记录堆栈并返回 500 JSON；内部错误细节不返回给客户端。
- 任意 SQL 执行的固有风险由使用者与 MySQL 账号权限承担；需要只读时使用 `-read-only` 并配合只读数据库账号。

## 9. 前端设计

- 布局：顶部状态栏；左侧连接表单与数据库对象树；右侧工具栏（目标库选择、执行、取消、耗时状态）、SQL 编辑区、结果/消息/历史标签页。
- 状态：`sessionId`、当前库、当前结果、历史记录；连接参数（除密码）存 `localStorage`，历史 SQL 最多 50 条存 `localStorage`。
- 交互：`Ctrl/Cmd+Enter` 执行选中内容或全部 SQL；`Tab` 插入缩进；查询中显示取消按钮；对象树点击表名自动插入 `SELECT * FROM \`db\`.\`table\` LIMIT 100` 并按需加载字段。
- SQL 提示（`web/suggest.js`）：在编辑器中根据光标前 token 前缀提示关键字、数据库名、当前库的表与已缓存字段；支持 `db.` 补全表名、`table.` 与 `FROM/JOIN` 别名补全字段；字符串、单行注释、块注释内不触发；`↑/↓` 选择、`Enter`/`Tab` 采纳、`Esc` 关闭、`Ctrl+Space` 手动触发；弹窗位置由镜像元素计算光标坐标，交互全部用 `textContent` 构建 DOM。
- 元数据缓存：对象树与 SQL 提示共用 `getTables` / `getColumns` 缓存与去重请求，刷新数据库列表或断开连接时清空。
- 结果表格使用 `textContent` 渲染，防止 SQL 数据被当作 HTML 注入；`NULL` 有独立样式；长文本通过 `title` 显示全文；展示截断、耗时与影响行数。
- 导出：下载 CSV 带 UTF-8 BOM 与 CRLF（Excel 打开中文不乱码）；复制 CSV 为不带 BOM 的文本；字段均按 RFC 4180 转义，`NULL` 输出为空字段。
- 连接表单仅持久化主机、端口、用户名、数据库、TLS 到 `localStorage`，密码只在输入框和请求体中出现；历史包含成功与失败记录（最多 50 条）。
- 连接请求带有 15 秒的浏览器端超时（`AbortController`），即使服务端或网络异常，按钮也会从“连接中…”恢复并显示超时提示；服务端 `/api/connect` 自身另有 10 秒连接超时。

## 10. 测试与验证

- 核心层单元测试：语句分类/只读判断、值转换、DSN 构造与校验、会话缺失/空闲回收/关闭。
- HTTP 层测试：`httptest` + 模拟 `Backend`，覆盖参数校验、请求体限制、只读拒绝、MySQL 错误映射、超时/取消、鉴权、跨源拒绝、Content-Type、未知路由与 panic 恢复。
- 集成测试：设置 `MYSQL_TEST_DSN` 时连接真实 MySQL，验证连接、元数据、中文/NULL/大整数/DECIMAL/二进制值、截断、只读拦截、写操作执行、超时与会话关闭；未设置时自动跳过。本项目已用 MySQL 8.4.8 临时实例运行通过，并对构建出的 `bin/sqlclient.exe` 做了 API 级冒烟验证。
- 前端脚本用 `node --check web/app.js`、`node --check web/suggest.js` 做语法校验；SQL 提示逻辑用无头 Chrome 临时测试页验证，界面交互与导出功能按 `README.md` 手工清单验证。

## 11. 已知限制

- 不支持多语句、事务交互式会话、存储过程多结果集；`WITH` 在只读模式下按读语句放行，其内部若包含写操作需依赖 MySQL 账号权限或服务端只读设置兜底。
- 二进制列若内容恰好是合法 UTF-8 会按文本显示。
- 服务重启后内存会话失效，页面需重新连接。
- 元数据接口按 `information_schema` 查询，受当前 MySQL 账号可见范围限制。
- 单个会话最多同时维护 16 个按数据库划分的额外连接池；单页只维护一个活动会话，重新连接会先关闭旧会话。
- 空闲会话的实际关闭时间可能比 `-session-idle` 最多滞后一个回收间隔（间隔为 `min(-session-idle, 1m)`，不短于 1s）。
