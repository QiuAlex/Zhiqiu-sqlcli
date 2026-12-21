# Zhi Qiu Client 技术设计

## 1. 目标与范围

`Zhi Qiu Client` 是一个本机单用户的 MySQL / Redis Web 客户端：Go 进程提供 HTTP 服务和内嵌的浏览器界面，用户在页面中选择连接类型、填写连接信息、浏览对象（MySQL 库表结构 / Redis Key）、编辑并执行 SQL 或 Redis 命令、查看结果与历史。

范围内：

- 连接 MySQL（TCP，可选数据库与 TLS 模式）与 Redis（TCP，可选 ACL 用户名/密码、DB 编号、TLS 模式），断开后关闭连接池/客户端。
- MySQL 左侧对象树：数据库 → 可折叠分组（表/视图、存储过程、函数）；表字段默认折叠，点击表行“字段”按钮按需加载；存储过程/函数点击自动执行 `SHOW CREATE` 查看定义。
- Redis 左侧对象面板：逻辑数据库（`db0`…）→ 按需 `SCAN` 分页加载 Key（支持匹配模式、加载更多），显示类型与 TTL，点击 Key 自动生成并执行对应的预览命令。
- SQL / Redis 命令执行：单条语句或命令、支持执行选中文本、超时、浏览器端取消、最大行数截断。
- 结果展示：列名与类型、表格、`NULL` 与二进制值可辨识、耗时、影响行数；MySQL 与 Redis 共用结果表格、历史、复制与导出 CSV。
- 可选只读模式（MySQL 关键字白名单；Redis 只读命令/子命令白名单）与 HTTP Basic Auth；默认只监听回环地址。
- 保存的连接同时支持 MySQL 与 Redis，类型随连接配置一起加密保存。

不在范围内（第一版）：

- 多语句批量执行、事务管理界面、结果集编辑、存储过程多结果集、Redis Pub/Sub 订阅界面、Redis Cluster/哨兵拓扑管理、SSH 隧道、多用户共享/云同步连接配置、多用户与权限系统、DDL 可视化设计器。

## 2. 技术选型

- 语言：Go 1.26，标准库 `net/http`（Go 1.22+ 方法/路径模式路由）。
- MySQL 驱动：`github.com/go-sql-driver/mysql`（`database/sql` 连接池、`QueryContext`、`ExecContext`、上下文取消）。
- Redis 客户端：`github.com/redis/go-redis/v9`。每个会话按 DB 维护独立 `*redis.Client`，固定 `Protocol: 2`（RESP2 回复结构稳定，便于通用命令结果表格化），上下文超时/取消由请求 context 控制，每个 DB 使用单连接顺序执行命令。
- 测试辅助：`github.com/alicebob/miniredis/v2`（`internal/redisx` 与 HTTP 端到端测试，无需外部 Redis）。
- 前端：原生 HTML/CSS/ES Module JavaScript，`go:embed` 内嵌，无 Node 构建、无 CDN、无外部网络依赖。
- 持久化：会话只在服务端内存中保存；保存的连接与（可选的）密码由服务端加密写入本地缓存文件（默认 `os.UserCacheDir()/sqlclient`，可用 `-data-dir` 覆盖）；浏览器 `localStorage` 仅保存界面偏好和历史。

性能说明：该工具的瓶颈是数据库/Redis 执行、网络往返与浏览器渲染，Go 后端开销很小；不引入 Rust 等更高复杂度技术栈。

## 3. 目录结构

```
cmd/sqlclient/          程序入口：参数解析、依赖装配、优雅退出
internal/dbx/           后端无关共享层
  types.go              ConnConfig、SessionInfo、QueryResult、KeyInfo/KeyPage、
                        Backend/KeyBackend 接口、哨兵错误与错误包装类型
  config.go             按 Kind 的默认值（端口/TLS/数据库）与校验、Redis DB 编号解析
  limiter.go            SessionLimiter：MySQL 与 Redis 共享的会话数量上限
internal/mysqlx/        MySQL 核心层
  config.go             MySQL DSN 构造（由 dbx.ConnConfig 生成）与名称/SQL 校验
  types.go              dbx 类型的别名与 MySQL Backend 接口
  manager.go            会话管理器、连接池工厂、空闲回收、会话上限
  session.go            会话生命周期与按数据库连接池
  metadata.go           databases / tables / columns / routines 查询
  query.go              语句分类、只读判断、查询与写操作执行
  convert.go            结果值转换
internal/redisx/        Redis 核心层
  config.go             go-redis Options、TLS 配置、超时策略
  manager.go            会话管理器、按 DB 客户端、空闲回收、Query/Keys/Databases、
                        ReplyError、会话上限
  command.go            命令解析（引号/转义）、受限命令、只读命令/子命令白名单
  format.go             Redis 回复到表格结果（QueryResult）的格式化与截断
  integration_test.go   可选真实 Redis 集成测试（REDIS_TEST_ADDR）
internal/connstore/     加密保存的连接配置（MySQL/Redis）
  store.go              配置 CRUD、AES-256-GCM 整文件加密、密钥文件、原子写入
internal/httpapi/       HTTP 层
  server.go             配置、路由与 Handler 装配
  middleware.go         安全响应头、跨源检查、Content-Type、Basic Auth、恢复
  respond.go            统一 JSON 响应、MySQL/Redis 错误映射
  connections.go        connect / disconnect、按会话归属分发 Query/Databases
  connections_store.go  /api/connections 保存的连接接口
  metadata.go           元数据接口
  keys.go               /api/sessions/{sid}/redis/keys（SCAN 分页）
  query.go              查询/命令执行接口与超时
web/                    内嵌前端（embed.go、index.html、styles.css、app.js、suggest.js、connections.js）
docs/                   技术设计文档
```

## 4. 连接配置与驱动

### 4.1 统一连接配置

- `dbx.ConnConfig` 字段：`kind`（`mysql` / `redis`，空值按 `mysql` 处理以兼容旧请求）、`host`、`port`、`user`、`password`、`database`、`tls`。
- `Normalize()` 按类型填充默认值并去除非敏感字段首尾空白：MySQL 端口 `3306`、TLS `preferred`；Redis 端口 `6379`、TLS `false`；主机默认 `127.0.0.1`，支持 `[::1]` 形式 IPv6。
- `Validate()` 校验：主机不能为空或包含空白/路径字符；端口 `1–65535`；用户名最长 128。
  - MySQL：用户名必填；`database` 为库名（长度 ≤ 128，可空）；TLS 仅 `preferred`、`false`、`true`、`skip-verify`。
  - Redis：用户名可选（ACL）；`database` 为空、`0–255` 的整数或 `dbN` 形式；TLS 仅 `false`、`preferred`、`true`、`skip-verify`。
- 校验失败返回 `*dbx.ValidationError`，HTTP 层统一映射为 `400 invalid_request`。

### 4.2 MySQL

- 使用 `mysql.NewConfig()` 构造配置，不拼接字符串 DSN（`mysqlx.DSN(cfg, database)`）。
- 固定 `utf8mb4`（`Collation = "utf8mb4_general_ci"`），`MultiStatements = false`，`ParseTime = false`（时间等值按原始文本返回，避免时区改写），启用 `AllowNativePasswords`、`CheckConnLiveness`，`DialTimeout = 10s`、`WriteTimeout = 10s`。
- TLS 模式：`preferred`（默认，能加密则加密，否则回退明文）、`false`、`true`、`skip-verify`；其他值拒绝。
- 每个会话在内存中保存带密码的 `ConnConfig`（绝不序列化、不写日志），按需用它构造 `mysql.Config`。查询某个数据库时，会话按数据库名维护独立连接池（DSN 的 `DBName` 即目标库），避免在共享连接上执行 `USE` 导致连接池状态串库。未指定数据库时使用连接时确定的默认池。
- 每个池 `SetMaxOpenConns(4)`、`SetMaxIdleConns(2)`、`ConnMaxIdleTime = 5m`、`ConnMaxLifetime = 30m`；每个会话最多 16 个按数据库划分的额外连接池。会话断开或空闲回收时关闭全部池。

### 4.3 Redis

- 由 `dbx.ConnConfig` 与目标 DB 编号构造 `redis.Options`：`Addr = host:port`、`Username`、`Password`、`DB`、`Protocol = 2`。
- 超时与取消：`DialTimeout = 10s`、`DialerRetries = 1`、`MaxRetries = -1`（不自动重放写命令）、`ReadTimeout = -1`、`WriteTimeout = -1`、`ContextTimeoutEnabled = true`，由请求 context（`-query-timeout` / 浏览器中止）控制读写截止时间。
- 连接池：`PoolSize = 1`、`ConnMaxIdleTime = 5m`、`ConnMaxLifetime = 30m`；每个会话/DB 使用单连接顺序执行命令，使 `MULTI`/`EXEC` 等连接状态命令保持在同一条连接上。
- TLS：`false`/空不启用；`skip-verify` 启用 TLS 且跳过证书校验；`true`/`preferred` 启用 TLS 并校验服务器证书（`ServerName = host`）；最低 TLS 1.2。Redis 的 `preferred` 不做明文回退（按 `true` 处理），前端默认选择 `false`。
- 按 DB 隔离：与 MySQL 类似，会话保存默认 DB 的 `root` 客户端，并按键（DB 编号）懒创建额外客户端（每个会话最多 16 个额外 DB），每个客户端在 `Options.DB` 中绑定目标 DB，避免依赖连接池中共享连接的 `SELECT` 状态。前端 DB 下拉框切换时随查询请求发送 `database = dbN`。命令中直接执行 `SELECT` 会被拒绝并提示使用下拉框。
- 数据库列表：`CONFIG GET databases` 获取配置的 DB 数量（`1–256`），若 `CONFIG` 被禁用或重命名则回退为 16 个；返回名称固定为 `db0`、`db1`…

## 5. 会话管理

- `POST /api/connect` 按归一化后的 `kind` 分发给 MySQL 或 Redis 管理器；管理器用带超时的 `Ping`/`PING` 验证连接，失败不保留会话。
- 会话 ID 使用 `crypto/rand` 生成 128 bit 随机值（十六进制 32 字符）。
- 会话上限：`-max-sessions` 由 `dbx.SessionLimiter` 统一计数，MySQL 与 Redis 共享同一个上限；获取不到名额时返回 `429 too_many_sessions`，断连/空闲回收/整体关闭时释放名额。
- 每次访问更新 `lastUsed`（原子时间戳）；两个管理器各自运行后台回收器，按 `min(-session-idle, 1m)` 且不短于 1s 的间隔调用 `CloseIdle`，关闭空闲超过 `-session-idle` 的会话。
- 进程优雅退出与 `CloseAll` 会关闭全部会话并释放名额。
- 密码不写日志、不在连接列表 JSON 中返回；仅在勾选保存密码时写入加密缓存，前端回填/显示时按需通过本机接口获取。

### 5.1 保存的连接与加密缓存

- 默认目录为 `os.UserCacheDir()` 下的 `sqlclient`（可用 `-data-dir` 覆盖），包含 `connections.dat`（密文）与 `secret.key`（32 字节随机主密钥，权限 0600）。
- `connections.dat` 的内容是 AES-256-GCM 加密的整个 JSON 文件（包含类型、主机、端口、用户名、默认库/Redis DB、TLS 与可选密码），每次保存使用新随机 nonce；保存采用同目录临时文件 + 重命名的原子写入，避免半写文件。
- 配置保存 `kind`（缺省为 `mysql`，旧缓存文件中的记录自动按 MySQL 读取）；Redis 配置规范化端口 `6379`、TLS `false`、数据库编号为 `"0"`～`"N"`，用户可空；连接配置最多保留 30 条，按 `updatedAt` 降序。
- 配置 ID 由类型、主机、端口、用户名、默认库/DB、TLS 计算 SHA-256 前缀，因此同一主机端口可以分别保存 MySQL 与 Redis 配置；`savePassword=false` 时会清除该配置已保存的密码。
- 读取时若发现密文存在但 `secret.key` 缺失、密钥长度错误或解密失败，服务启动报错而不是静默解密失败或生成新密钥覆盖。
- API 列表只返回不含密码的视图（含 `kind`、`hasPassword` 等）；`GET /api/connections/{id}/password` 按需返回解密后的密码，仅用于本机浏览器回填/显示，响应头 `Cache-Control: no-store`。

## 6. 执行模型

### 6.1 MySQL SQL

1. 去除 SQL 开头的空白与注释（`-- `、`#`、`/* ... */`），读取首个关键字并转大写。
2. 只读模式（`-read-only`）下仅放行 `SELECT`、`SHOW`、`DESCRIBE`、`DESC`、`EXPLAIN`、`WITH`、`TABLE`、`VALUES`；其余返回 403。这是辅助保护，不是安全边界，真正的权限控制依赖 MySQL 账号授权。
3. 查询类关键字走 `QueryContext`，其余走 `ExecContext`。默认只支持单条语句（驱动的 `MultiStatements=false`）。
4. 查询读取最多 `-max-rows` 行，再多探测一行以设置 `truncated=true`，随后关闭结果集；驱动流式读取，不会一次性加载全部行。
5. 执行前后使用请求上下文控制超时（`-query-timeout`）；浏览器通过 `AbortController` 中止 `fetch`，HTTP 请求上下文被取消，驱动取消底层查询。
6. 返回结果包含列元数据、行（所有非空值统一转为字符串，避免浏览器 JavaScript 丢失 `BIGINT`/`DECIMAL` 精度）、行数、是否截断、影响行数、`lastInsertId`、耗时与语句类型。
7. 值转换：`NULL` → `null`；合法 UTF-8 字节 → 字符串；非法 UTF-8 二进制 → `0x` 十六进制；其他类型转字符串。
8. 错误映射：MySQL 错误返回 `400`、`code="mysql_error"`、`mysqlCode` 与 `message`；校验失败 `400`、只读拦截 `403`、会话不存在 `404`、会话过多 `429`、请求体过大 `413`、SQL 过长 `413`、查询超时 `504`、客户端取消 `499`；非 MySQL 服务端错误的连接失败（如拒绝连接）返回 `502`、`code="connect_failed"`。

### 6.2 Redis 命令

1. 命令解析（`redisx.ParseCommand`）：去除首尾空白；一行只允许一条命令（引号外出现换行直接拒绝）；按空白拆分参数，支持单引号/双引号及常用反斜杠转义（`\n`、`\r`、`\t`、`\b`、`\a`、`\xHH`、`\"` 等），相邻的引号/非引号片段拼接为一个参数，空引号表示空字符串；引号未闭合返回校验错误，空命令返回 `ErrEmptySQL`。
2. 受限命令（`CheckSupportedCommand`）：`SELECT`（切换 DB 请用工具栏下拉框）、`SUBSCRIBE`/`PSUBSCRIBE`/`SSUBSCRIBE`/`MONITOR`（长期占用连接/接管协议）、`AUTH`（连接表单负责）、`HELLO`、`QUIT`、`RESET` 会被拒绝并返回 `400 invalid_request` 与中文原因。
3. DB 选择：请求未传 `database` 时使用连接默认 DB；否则解析为 `0–255` 的 DB 编号，非法值返回校验错误；会话按 DB 复用/懒创建独立客户端。
4. 只读模式（`-read-only`）使用白名单：
   - 顶层只读命令：字符串/键类（GET、MGET、GETRANGE、STRLEN、LCS、EXISTS、TYPE、TTL、PTTL、EXPIRETIME、PEXPIRETIME、KEYS、SCAN、RANDOMKEY、DBSIZE、DUMP）、位图只读命令、Hash/列表/集合/有序集合/Stream 读取与扫描命令、`PFCOUNT`、地理只读命令、`INFO`、`TIME`、`LASTSAVE`、`PING`、`ECHO`、`COMMAND`、`OBJECT`、`MEMORY`、`PUBSUB` 等。
   - 子命令白名单：`CLIENT`（INFO/LIST/GETNAME/ID）、`CONFIG`（仅 GET）、`SLOWLOG`（GET/LEN）、`LATENCY`（LATEST/HISTORY/GRAPH/DOCTOR）、`ACL`（WHOAMI/LIST/GETUSER/CAT/USERS）、`CLUSTER`（INFO/NODES/KEYSLOT/COUNTKEYSINSLOT/GETKEYSINSLOT/SLOTS/SHARDS/MYSHARDID/LINKS）、`FUNCTION`（LIST/STATS）、`SCRIPT`（EXISTS）。
   - 其余命令（如 SET/DEL/HSET/EXPIRE/CONFIG SET/CLIENT KILL/EVAL/FLUSHALL/MULTI）返回 `403 read_only`。这是辅助保护，不是安全边界。
5. 执行：通过 `client.Do(ctx, args...)` 发送；`redis.Nil` 视为 `nil` 值；Redis 服务端错误回复（实现 `redis.Error`）包装为 `*redisx.ReplyError`；连接/网络错误包装为 `*dbx.QueryError`；context 取消/超时直接返回 context 错误。
6. 结果格式化（`formatReply`，所有标量转为字符串以保留大整数精度）：
   - `INFO` → `section / field / value` 三列；
   - `HGETALL` → `field / value` 两列；`ZRANGE`/`ZREVRANGE`/`ZRANGEBYSCORE`/`ZREVRANGEBYSCORE`/`ZRANGEBYLEX`/`ZREVRANGEBYLEX` 带 `WITHSCORES` → `member / score`；
   - `SCAN`/`SSCAN` → `cursor / value`；`HSCAN` → `cursor / field / value`；`ZSCAN` → `cursor / member / score`；结果为空时仍返回一行展示 cursor；
   - `XRANGE`/`XREVRANGE` → `id / field / value` 展开；
   - 通用：`nil` → 单行 `value = NULL`；标量 → 单行 `value`；map → 按 key 排序的 `field / value`；标量数组 → 一列 `value` 多行；标量数组的数组 → 一列/两列（`field`/`value`）或多列 `col1…colN`；混合/深层嵌套 → 单列 `value`，标量原样、嵌套元素为紧凑 JSON；
   - 行数超过 `-max-rows` 时截断并设置 `truncated=true`；`StatementType` 固定为 `query`，`database` 为 `dbN`。
7. Key 浏览（`Manager.Keys`）：`SCAN cursor MATCH match COUNT count`，`count` 缺省 100、上限 500，`match` 缺省 `*`、长度上限 256；对本页每个 Key 用同一连接 pipeline 执行 `TYPE` 与 `TTL`（TTL 单位秒，`-1` 永不过期、`-2` 已不存在）；`TYPE` 返回 `none`/出错的 Key（在 SCAN 与 TYPE 之间过期）被跳过；页内去重；返回 `{keys:[{key,type,ttl}], cursor, done}`（`cursor=0` 且 `done=true` 表示遍历完成）。
8. 错误映射：Redis 服务端错误回复返回 `400`、`code="redis_error"` 与 `message`；连接失败（无法建连）返回 `502 connect_failed`；校验/只读/会话/超时/取消与 MySQL 共用相同状态码语义。

## 7. HTTP API

所有请求与响应使用 UTF-8 JSON（静态资源除外）。错误格式统一为：

```json
{"error":{"code":"mysql_error","message":"...","mysqlCode":1064}}
```

Redis 服务端错误：

```json
{"error":{"code":"redis_error","message":"WRONGTYPE Operation against a key holding the wrong kind of value"}}
```

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/health` | 健康检查，返回 `{"status":"ok"}` |
| POST | `/api/connect` | 请求 `{kind,host,port,user,password,database,tls}`；`kind` 缺省为 `mysql`；返回 `{sessionId,kind,serverVersion,database}` |
| DELETE | `/api/sessions/{sid}` | 断开会话并关闭连接池/客户端，返回 204 |
| GET | `/api/sessions/{sid}/databases` | MySQL 返回 `{databases:[...]}`；Redis 返回 `{databases:["db0",...]}` |
| GET | `/api/sessions/{sid}/databases/{db}/tables` | 仅 MySQL，返回 `{tables:[{name,type,comment}]}` |
| GET | `/api/sessions/{sid}/databases/{db}/tables/{table}/columns` | 仅 MySQL，返回 `{columns:[{name,type,nullable,key,default,extra,comment}]}` |
| GET | `/api/sessions/{sid}/databases/{db}/routines` | 仅 MySQL，返回 `{routines:[{name,type,returns,comment}]}`（`type` 为 `PROCEDURE` 或 `FUNCTION`，来自 `information_schema.ROUTINES`） |
| GET | `/api/sessions/{sid}/redis/keys` | 仅 Redis，查询参数 `db`（`db0`/`0`，空则默认 DB）、`cursor`（无符号整数，默认 0）、`match`（glob，默认 `*`）、`count`（1–500，默认 100）；返回 `{keys:[{key,type,ttl}],cursor,done}` |
| POST | `/api/sessions/{sid}/query` | 请求 `{sql,database}`；MySQL 执行 SQL，Redis 执行单条命令（`database` 为 `dbN` 或空）；返回统一结果结构 |
| GET | `/api/connections` | 列出保存的连接（不含密码，包含 `kind`、`hasPassword` 等字段） |
| POST | `/api/connections` | 请求 `{kind,host,port,user,password,database,tls,savePassword}`；创建/更新连接，密码仅在 `savePassword=true` 时加密入库；返回连接视图 |
| DELETE | `/api/connections/{id}` | 删除保存的连接，返回 204 |
| GET | `/api/connections/{id}/password` | 按需返回解密后的密码 `{password}`（不缓存） |

分发与校验：

- `/api/connect` 按归一化后的 `kind` 路由到对应后端；未知类型返回 `400 invalid_request`，后端未启用返回 `503 backend_unavailable`。
- 会话查询/数据库列表/断开按“先 MySQL，未命中会话（`ErrSessionNotFound`）再 Redis”的顺序分发；`/redis/keys` 只访问 Redis；`/tables`、`/columns`、`/routines` 只访问 MySQL。
- 请求体上限 1 MiB，只接受单个 JSON 对象且拒绝未知字段；SQL/命令长度上限 256 KiB；数据库名、表名、Key 匹配模式长度受限；MySQL 元数据查询全部使用占位符参数，不拼接用户输入；Redis 命令参数由解析器生成并通过 `Do` 逐参数发送，不拼接协议文本。

## 8. 安全设计

- 默认监听 `127.0.0.1:7788`；监听非回环地址且未配置 `-auth` 时启动告警。
- `-auth user:password` 可选启用 HTTP Basic Auth，覆盖 API 与界面。
- 浏览器跨源防护：不存在任何 CORS 允许头；API 请求若携带 `Origin` 且主机与 `Host` 不一致，或 `Sec-Fetch-Site: cross-site`，则返回 403；`POST` 的 `Content-Type` 必须为 `application/json`。会话 ID 不放在 Cookie 中，不依赖 Cookie 鉴权。
- 响应头：`X-Content-Type-Options: nosniff`、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer`、`Cache-Control: no-store` 与严格的 `Content-Security-Policy`（`default-src 'self'`，禁止外部资源与内联脚本/样式）。
- 可选 `-auth` 使用常量时间比较校验 Basic Auth；`WWW-Authenticate` 带 UTF-8 声明。
- 请求 panic 由最外层恢复中间件捕获，记录堆栈并返回 500 JSON；内部错误细节不返回给客户端。
- 任意 SQL 或 Redis 命令执行的固有风险由使用者与数据库账号权限承担；需要只读时应使用 `-read-only` 并配合 MySQL 只读账号 / Redis ACL 只读账号。Redis 的危险管理命令（如 `FLUSHALL`、`CONFIG SET`、`EVAL`、`DEBUG`）在非只读模式下可用，等同于账号权限。
- 为保持会话模型安全，Redis `SELECT`、订阅/监视类命令与连接协议级命令被显式拒绝；每个 DB 仅使用单连接顺序执行。
- 加密缓存保护静态存储：整个连接文件加密（同时包含 MySQL 与 Redis 配置），默认不写入浏览器存储；但 `secret.key` 与 `connections.dat` 位于同一用户目录，无法抵御能以同一操作系统用户身份读取文件的恶意程序；接口可返回明文密码用于回填/显示，因此服务默认只监听 `127.0.0.1`，暴露到网络时应至少启用 `-auth`。

## 9. 前端设计

- 布局：顶部状态栏（含左侧栏收起/展开按钮，中间居中显示连接状态与连接对象，如 `已连接 · MySQL 8.0.31 · root@host:port / db` 或 `已连接 · Redis · host:port / dbN`，未连接时显示“未连接”）；左侧连接操作区（“连接”按钮、“断开”按钮）与对象面板（头部“schema”“刷新”按钮，对象树只显示默认数据库和勾选的数据库）；右侧工具栏（目标库/DB 选择、执行、取消、耗时状态）、编辑器、可拖动分隔条、结果/消息/历史标签页；分隔条支持指针拖动与 `↑/↓` 键盘调整，侧栏折叠状态和结果区高度比例存于 `localStorage` 的 `sqlclient.ui.layout.v1`。
- 连接弹窗：点击左侧“连接”按钮打开模态连接配置窗口（`role="dialog"`，包含保存的连接、连接类型、主机/端口、用户名、密码、记住密码、数据库、TLS 模式与连接按钮）；支持“关闭”按钮、点击遮罩与 `Esc` 关闭；打开时聚焦主机输入框，关闭后焦点回到“连接”按钮；连接成功后自动关闭，连接失败/保存配置失败在弹窗与状态栏提示；会话失效时自动打开弹窗显示原因。切换类型时自动调整默认端口（3306/6379）、用户名/数据库标签与占位符、密码占位符、TLS 默认值（Redis 默认 `false` 并禁用 `preferred` 选项）、编辑器占位符与刷新按钮提示。MySQL 下用户名必填；Redis 下用户名可选、数据库为 DB 编号。
- 状态：`sessionId`、`kind`（当前后端）、`formKind`、当前库/DB、当前结果、历史记录、保存的连接列表、已选数据库集合 `selectedDbs`、侧栏折叠状态与结果区比例；历史记录最多 50 条存 `localStorage`，MySQL 与 Redis 共用。
- 数据库显示选择：对象面板“schema”按钮打开模态数据库列表（默认数据库固定勾选并标注“默认”，其余可多选，勾选即时刷新对象树）；对象树只显示默认数据库与勾选的数据库，未选择时显示“未选择数据库”；切换/断开连接时清空选择。工具栏右侧状态栏仅展示查询/操作反馈（初始、连接成功与断开后为空）。
- MySQL 交互：`Ctrl/Cmd+Enter` 执行选中内容或全部 SQL；`Tab` 插入缩进；查询中显示取消按钮；展开数据库时同时加载表/视图与存储过程/函数，非空时以可折叠分组显示“表 (N)”“存储过程 (N)”“函数 (N)”（默认折叠，均无对象时显示“没有对象”）；展开“表”分组后点击表名自动插入 `SELECT * FROM \`db\`.\`table\` LIMIT 100`（不自动展开字段），点击表行右侧“字段”按钮才展开/折叠并按需加载字段；展开“存储过程/函数”分组后点击名称自动插入并执行 `SHOW CREATE PROCEDURE/FUNCTION \`db\`.\`name\``，在结果/消息区查看定义。
- Redis 交互：左侧显示 `db0`… 节点，展开后请求 `/api/sessions/{sid}/redis/keys`（每页 100 个）并渲染 Key 行（Key 名、类型标签、TTL 秒数/无过期）；“匹配模式”输入框回车或点击“刷新”重新加载；`done=false` 时提供“加载更多”追加下一页。点击 Key 自动生成并执行预览命令（字符串 `GET`、Hash `HGETALL`、列表 `LRANGE key 0 99`、集合 `SMEMBERS`、有序集合 `ZRANGE key 0 99 WITHSCORES`、Stream `XRANGE key - +`；特殊字符使用双引号转义），并选中对应 DB；上一条命令仍在执行时只插入命令到编辑器并提示稍候。工具栏“数据库”标签在 Redis 下显示为“DB”。
- 提示（`web/suggest.js`）：通过 `getKind` 感知当前后端；MySQL 下沿用 SQL 关键字/数据库/表/字段补全；Redis 下仅在命令首词处提示常用命令名（GET/SET/HGETALL/SCAN/INFO 等）。字符串、注释内不触发；`↑/↓` 选择、`Enter`/`Tab` 采纳、`Esc` 关闭、`Ctrl+Space` 手动触发；弹窗位置由镜像元素计算光标坐标，交互全部用 `textContent` 构建 DOM。
- 元数据缓存：MySQL 对象树与 SQL 提示共用 `getTables` / `getColumns` 缓存与去重请求，刷新数据库列表或断开连接时清空；Redis Key 列表不做跨刷新缓存。
- 结果表格使用 `textContent` 渲染，防止数据被当作 HTML 注入；`NULL` 有独立样式；长文本在单元格内自动换行完整显示（不再用省略号截断，保留 `title`）；JSON 对象/数组字符串（如 Redis string/hash value、MySQL JSON 列）自动按 2 空格缩进格式化并做语法高亮（key / string / number / boolean / null 分色，全部用 `textContent` 构建 DOM；超过 200000 字符时不美化）；展示截断、耗时与影响行数；MySQL 与 Redis 共用结果/消息/历史与 CSV 导出（下载带 UTF-8 BOM、复制不带 BOM）。
- 连接配置（`web/connections.js` + 服务端 `internal/connstore`）：全部由服务端加密缓存管理；前端通过 `/api/connections` 列出、保存、删除，选择配置时调用 `/api/connections/{id}/password` 按需取回密码并回填；成功连接后自动保存当前配置（含 `kind`）；点击“连接/切换连接”切换到另一个 MySQL/Redis 服务器并先关闭旧会话；选择“（新连接）”重置表单。浏览器 `localStorage` 不保存连接或密码。
- 密码默认不保存；勾选“保存密码”后由服务端加密保存，密码框右侧“显示/隐藏”按钮切换输入框类型；历史包含成功与失败记录（最多 50 条）。
- 连接请求带有 15 秒的浏览器端超时（`AbortController`），即使服务端或网络异常，按钮也会从“连接中…”恢复并显示超时提示；服务端 `/api/connect` 自身另有 10 秒连接超时。

## 10. 测试与验证

- `internal/dbx`：`ConnConfig` 按 kind 的默认值与校验、`ParseRedisDB`、`DialError` 消息、`SessionLimiter` 获取/释放/上限。
- `internal/mysqlx`：原有语句分类/只读判断、值转换、DSN 构造与校验、会话缺失/空闲回收/关闭。
- `internal/redisx`：命令解析（引号、转义、拼接、换行/未闭合引号拒绝）、只读白名单/子命令白名单、受限命令、回复格式化（标量/NULL/数组/嵌套/HGETALL/WITHSCORES/SCAN 系列/INFO/XRANGE/截断）；基于 miniredis 的管理器测试覆盖连接、SET/GET（含带空格 Key）、NULL、HGETALL、WRONGTYPE → `ReplyError`、命令校验、取消传播、断开、只读拦截、`-max-rows` 截断、DB 隔离、Key SCAN 分页/匹配/类型/TTL/DB 隔离/参数校验、`Databases`、会话上限、共享 limiter、空闲回收、连接失败与取消。设置 `REDIS_TEST_ADDR` 时运行真实 Redis 集成测试。
- `internal/httpapi`：原有 MySQL HTTP 测试，以及 Redis 路由与接口测试（按 kind 连接分发与默认值、未知类型/未启用后端/认证失败/建连失败、查询路由与只读透传、`redis_error` 映射、数据库列表/断开回退、Key 接口参数转发/默认值/校验/错误映射、真实 `redisx.Manager + miniredis` 端到端连接/执行/Key/断开）。
- `internal/connstore`：原有加密与密码测试，以及 Redis 配置默认值/标签/密码回读、MySQL 与 Redis 同主机端口不同 ID、旧配置缺省 MySQL、非法 DB 拒绝。
- 前端脚本用 `node --check web/app.js`、`node --check web/suggest.js`、`node --check web/connections.js` 做语法校验；并核对 `app.js` 使用的 DOM id 均存在于 `index.html`。实际构建 `bin/sqlclient.exe` 后做了 API 冒烟验证（健康检查、静态页、MySQL/Redis 建连失败映射、未知类型拒绝、连接列表）。
- 集成测试：设置 `MYSQL_TEST_DSN` 时连接真实 MySQL；本项目已用 MySQL 8.4.8 临时实例运行通过。界面交互与导出功能按 `README.md` 手工清单验证。

## 11. 已知限制

- 不支持多语句、事务交互式会话、存储过程多结果集；`WITH` 在只读模式下按读语句放行，其内部若包含写操作需依赖 MySQL 账号权限或服务端只读设置兜底。
- Redis 每次只执行一条命令；不支持 `SELECT`（使用 DB 下拉框）、`SUBSCRIBE`/`PSUBSCRIBE`/`SSUBSCRIBE`/`MONITOR`、`AUTH`/`HELLO`/`QUIT`/`RESET`。每个会话/DB 使用单连接顺序执行，`MULTI`/`EXEC`、`WATCH` 等状态命令需自行成对使用。
- Redis 回复由客户端一次性读取后再按 `-max-rows` 截断；`KEYS` 等全量命令可能阻塞服务器，建议使用 `SCAN`。
- Redis 模块返回的非标准/深层嵌套回复以紧凑 JSON 单元格展示；`INFO` 按 `key:value` 行简单解析；`CONFIG` 被禁用时数据库列表回退为 16 个；Redis 的 TLS `preferred` 按 `true`（校验证书）处理。
- 单个会话最多同时维护 16 个 MySQL 额外数据库连接池或 16 个额外 Redis DB 客户端；单页只维护一个活动会话，重新连接会先关闭旧会话。
- 空闲会话的实际关闭时间可能比 `-session-idle` 最多滞后一个回收间隔（间隔为 `min(-session-idle, 1m)`，不短于 1s）。
- 服务重启后内存会话失效，页面需重新连接；保存的连接加密缓存只保存在运行服务的这台机器上，不跨浏览器或设备同步；`secret.key` 与密文同目录，能避免明文落盘，但不能抵御能以同一用户身份读取文件的恶意程序。
- `-read-only` 对 Redis 是白名单式辅助保护，无法覆盖所有模块命令；真正的权限边界依赖 Redis ACL 只读账号。
