# Zhi Qiu Client 技术设计

## 1. 目标与范围

`Zhi Qiu Client` 是一个本机单用户的 MySQL Web 客户端：Go 进程提供 HTTP 服务和内嵌的浏览器界面，用户在页面中填写 MySQL 连接信息、浏览库表结构、编辑并执行 SQL、查看结果与历史。

范围内：

- 连接 MySQL（TCP，可选数据库，可选 TLS 模式），断开后关闭连接池。
- 左侧对象树：数据库 → 表/视图 → 字段（按需加载）。
- SQL 编辑与执行：单条语句、支持执行选中文本、超时、浏览器端取消、最大行数截断。
- 结果展示：列名与类型、表格、`NULL` 与二进制值可辨识、耗时、影响行数。
- 浏览器本地历史、复制结果、导出 CSV（UTF-8 BOM）。
- 可选只读模式与 HTTP Basic Auth；默认只监听回环地址。

不在范围内（第一版）：

- 多语句批量执行、事务管理界面、结果集编辑、存储过程多结果集、SSH 隧道、多用户共享/云同步连接配置、多用户与权限系统、DDL 可视化设计器。

## 2. 技术选型

- 语言：Go 1.26，标准库 `net/http`（Go 1.22+ 方法/路径模式路由）。
- MySQL 驱动：`github.com/go-sql-driver/mysql`（`database/sql` 连接池、`QueryContext`、`ExecContext`、上下文取消）。
- 前端：原生 HTML/CSS/ES Module JavaScript，`go:embed` 内嵌，无 Node 构建、无 CDN、无外部网络依赖。
- 持久化：会话只在服务端内存中保存；保存的连接与（可选的）密码由服务端加密写入本地缓存文件（默认 `os.UserCacheDir()/sqlclient`，可用 `-data-dir` 覆盖）；浏览器 `localStorage` 仅保存界面偏好、历史 SQL，以及一次性迁移旧版连接缓存的临时数据。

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
internal/connstore/     加密保存的连接配置
  store.go              配置 CRUD、AES-256-GCM 整文件加密、密钥文件、原子写入
internal/httpapi/       HTTP 层
  server.go             配置、路由与 Handler 装配
  middleware.go         安全响应头、跨源检查、Content-Type、Basic Auth、恢复
  respond.go            统一 JSON 响应与错误映射
  connections.go        connect / disconnect
  connections_store.go  /api/connections 保存的连接接口
  metadata.go           元数据接口
  query.go              查询接口与超时
web/                    内嵌前端（embed.go、index.html、styles.css、app.js、suggest.js、connections.js）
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
- 密码不写日志、不在连接列表 JSON 中返回；仅在勾选保存密码时写入加密缓存，前端回填/显示时按需通过本机接口获取。

### 5.1 保存的连接与加密缓存

- 默认目录为 `os.UserCacheDir()` 下的 `sqlclient`（可用 `-data-dir` 覆盖），包含 `connections.dat`（密文）与 `secret.key`（32 字节随机主密钥，权限 0600）。
- `connections.dat` 的内容是 AES-256-GCM 加密的整个 JSON 文件（包含主机、端口、用户名、默认库、TLS 与可选密码），每次保存使用新随机 nonce；保存采用同目录临时文件 + 重命名的原子写入，避免半写文件。
- 连接配置最多保留 30 条，按 `updatedAt` 降序；配置 ID 由主机、端口、用户名、默认库、TLS 计算 SHA-256 前缀；`savePassword=false` 时会清除该配置已保存的密码。
- 读取时若发现密文存在但 `secret.key` 缺失、密钥长度错误或解密失败，服务启动报错而不是静默解密失败或生成新密钥覆盖。
- API 列表只返回不含密码的视图（`hasPassword` 标记是否有已保存密码）；`GET /api/connections/{id}/password` 按需返回解密后的密码，仅用于本机浏览器回填/显示，响应头 `Cache-Control: no-store`。
- 旧版本曾把连接配置/密码存在浏览器 `localStorage` 的 `sqlclient.connections.v1`；新版前端启动时会将这些记录上传到服务端加密缓存，然后删除该浏览器 key。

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
| GET | `/api/connections` | 列出保存的连接（不含密码，返回 `hasPassword` 等字段） |
| POST | `/api/connections` | 请求 `{host,port,user,password,database,tls,savePassword}`；创建/更新连接，密码仅在 `savePassword=true` 时加密入库；返回连接视图 |
| DELETE | `/api/connections/{id}` | 删除保存的连接，返回 204 |
| GET | `/api/connections/{id}/password` | 按需返回解密后的密码 `{password}`（不缓存） |

校验：`host`（默认 `127.0.0.1`，拒绝空白与路径字符）、`port`（默认 3306，1–65535）、`user` 必填、`tls` 仅允许四种模式；请求体上限 1 MiB，只接受单个 JSON 对象且拒绝未知字段；SQL 长度上限 256 KiB；数据库名、表名必填且长度受限；元数据查询全部使用占位符参数，不拼接用户输入。

## 8. 安全设计

- 默认监听 `127.0.0.1:7788`；监听非回环地址且未配置 `-auth` 时启动告警。
- `-auth user:password` 可选启用 HTTP Basic Auth，覆盖 API 与界面。
- 浏览器跨源防护：不存在任何 CORS 允许头；API 请求若携带 `Origin` 且主机与 `Host` 不一致，或 `Sec-Fetch-Site: cross-site`，则返回 403；`POST` 的 `Content-Type` 必须为 `application/json`。会话 ID 不放在 Cookie 中，不依赖 Cookie 鉴权。
- 响应头：`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer`、`Cache-Control: no-store` 与严格的 `Content-Security-Policy`（`default-src 'self'`，禁止外部资源与内联脚本/样式）。
- 可选 `-auth` 使用常量时间比较校验 Basic Auth；`WWW-Authenticate` 带 UTF-8 声明。
- 请求 panic 由最外层恢复中间件捕获，记录堆栈并返回 500 JSON；内部错误细节不返回给客户端。
- 任意 SQL 执行的固有风险由使用者与 MySQL 账号权限承担；需要只读时使用 `-read-only` 并配合只读数据库账号。
- 加密缓存保护静态存储：整个连接文件加密，默认不写入浏览器存储；但 `secret.key` 与 `connections.dat` 位于同一用户目录，无法抵御能以同一操作系统用户身份读取文件的恶意程序；接口可返回明文密码用于回填/显示，因此服务默认只监听 `127.0.0.1`，暴露到网络时应至少启用 `-auth`。

## 9. 前端设计

- 布局：顶部状态栏（含左侧栏收起/展开按钮）；左侧连接表单与数据库对象树；右侧工具栏（目标库选择、执行、取消、耗时状态）、SQL 编辑区、可拖动分隔条、结果/消息/历史标签页；分隔条支持指针拖动与 `↑/↓` 键盘调整，侧栏折叠状态和结果区高度比例存于 `localStorage` 的 `sqlclient.ui.layout.v1`。
- 状态：`sessionId`、当前库、当前结果、历史记录、保存的连接列表、侧栏折叠状态与结果区比例；历史 SQL 最多 50 条存 `localStorage`。
- 交互：`Ctrl/Cmd+Enter` 执行选中内容或全部 SQL；`Tab` 插入缩进；查询中显示取消按钮；对象树点击表名自动插入 `SELECT * FROM \`db\`.\`table\` LIMIT 100` 并按需加载字段。
- SQL 提示（`web/suggest.js`）：在编辑器中根据光标前 token 前缀提示关键字、数据库名、当前库的表与已缓存字段；支持 `db.` 补全表名、`table.` 与 `FROM/JOIN` 别名补全字段；字符串、单行注释、块注释内不触发；`↑/↓` 选择、`Enter`/`Tab` 采纳、`Esc` 关闭、`Ctrl+Space` 手动触发；弹窗位置由镜像元素计算光标坐标，交互全部用 `textContent` 构建 DOM。
- 元数据缓存：对象树与 SQL 提示共用 `getTables` / `getColumns` 缓存与去重请求，刷新数据库列表或断开连接时清空。
- 结果表格使用 `textContent` 渲染，防止 SQL 数据被当作 HTML 注入；`NULL` 有独立样式；长文本通过 `title` 显示全文；展示截断、耗时与影响行数。
- 导出：下载 CSV 带 UTF-8 BOM 与 CRLF（Excel 打开中文不乱码）；复制 CSV 为不带 BOM 的文本；字段均按 RFC 4180 转义，`NULL` 输出为空字段。
- 连接配置（`web/connections.js` + 服务端 `internal/connstore`）：连接配置全部由服务端加密缓存管理；前端通过 `/api/connections` 列出、保存、删除，选择配置时调用 `/api/connections/{id}/password` 按需取回密码并回填；成功连接后自动保存当前配置；点击“连接/切换连接”切换到另一个 MySQL 服务器连接并先关闭旧会话；“新建连接”重置表单。浏览器 `localStorage` 不再保存连接或密码。
- 密码默认不保存；勾选“保存密码”后由服务端加密保存，选择配置时按需回填，密码框右侧“显示/隐藏”按钮切换输入框类型；历史包含成功与失败记录（最多 50 条）。
- 连接请求带有 15 秒的浏览器端超时（`AbortController`），即使服务端或网络异常，按钮也会从“连接中…”恢复并显示超时提示；服务端 `/api/connect` 自身另有 10 秒连接超时。

## 10. 测试与验证

- 核心层单元测试：语句分类/只读判断、值转换、DSN 构造与校验、会话缺失/空闲回收/关闭；`internal/connstore` 覆盖整文件加密不含明文、加解密回读、重启持久化、`savePassword` 开关清除密码、删除、校验与损坏/缺密钥错误。
- HTTP 层测试：`httptest` + 模拟 `Backend`，覆盖参数校验、请求体限制、只读拒绝、MySQL 错误映射、超时/取消、鉴权、跨源拒绝、Content-Type、未知路由、panic 恢复，以及 `/api/connections` 的增删查、密码不外泄、单独取密与校验错误。
- 集成测试：设置 `MYSQL_TEST_DSN` 时连接真实 MySQL，验证连接、元数据、中文/NULL/大整数/DECIMAL/二进制值、截断、只读拦截、写操作执行、超时与会话关闭；未设置时自动跳过。本项目已用 MySQL 8.4.8 临时实例运行通过，并对构建出的 `bin/sqlclient.exe` 做了 API 级冒烟验证。
- 前端脚本用 `node --check web/app.js`、`node --check web/suggest.js`、`node --check web/connections.js` 做语法校验；SQL 提示逻辑用无头 Chrome 临时测试页验证，连接 API 客户端/旧 localStorage 迁移用 Node 临时脚本验证；并实际启动 `bin/sqlclient.exe` 验证了保存连接后缓存文件不含明文、重启后能正确解密回读。界面交互与导出功能按 `README.md` 手工清单验证。

## 11. 已知限制

- 不支持多语句、事务交互式会话、存储过程多结果集；`WITH` 在只读模式下按读语句放行，其内部若包含写操作需依赖 MySQL 账号权限或服务端只读设置兜底。
- 二进制列若内容恰好是合法 UTF-8 会按文本显示。
- 服务重启后内存会话失效，页面需重新连接。
- 元数据接口按 `information_schema` 查询，受当前 MySQL 账号可见范围限制。
- 单个会话最多同时维护 16 个按数据库划分的额外连接池；单页只维护一个活动会话，重新连接会先关闭旧会话。
- 空闲会话的实际关闭时间可能比 `-session-idle` 最多滞后一个回收间隔（间隔为 `min(-session-idle, 1m)`，不短于 1s）。
- 保存的连接加密缓存只保存在运行服务的这台机器上，不跨浏览器或设备同步；`secret.key` 与密文同目录，能避免明文落盘，但不能抵御能以同一用户身份读取文件的恶意程序。
