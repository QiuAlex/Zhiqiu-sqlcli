# Zhi Qiu Client

一个简单的 MySQL / Redis Web 客户端：Go 单二进制内嵌网页，用来连接 MySQL（浏览库表结构、执行 SQL）和 Redis（执行命令、按 DB 浏览 Key）并查看结果。面向本机单用户使用。

## 快速开始

需要 Go 1.26+。

```bash
go run ./cmd/sqlclient
```

然后打开 <http://127.0.0.1:7788>，在“连接类型”中选择 MySQL 或 Redis 并填写连接信息，点击连接即可：

- MySQL：填写主机、端口（默认 3306）、用户名、密码（可选数据库与 TLS 模式）。
- Redis：填写主机、端口（默认 6379）、可选 ACL 用户名与密码、数据库编号（`0`–`255`，默认 `0`）与 TLS 模式（默认 `false` 不加密）。

成功连接过的服务器会出现在“保存的连接”中（带类型标记），后续选择后点击“连接/切换连接”即可切换。

构建可执行文件：

```bash
go build -o bin/sqlclient.exe ./cmd/sqlclient
./bin/sqlclient.exe
```

## 启动参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-addr` | `127.0.0.1:7788` | HTTP 监听地址 |
| `-read-only` | `false` | 只允许读操作：MySQL 仅放行 SELECT/SHOW/DESCRIBE/EXPLAIN/WITH 等；Redis 仅放行只读命令白名单（GET/SCAN/HGETALL/CONFIG GET 等） |
| `-max-rows` | `1000` | 单次查询或 Redis 命令最多返回的行数，超出会标记截断 |
| `-query-timeout` | `30s` | 单条查询或 Redis 命令的超时时间 |
| `-session-idle` | `30m` | 会话空闲多久后自动关闭（MySQL 与 Redis 共用，回收器间隔随该值缩短，最短 1 秒） |
| `-max-sessions` | `20` | MySQL 与 Redis 同时存在的会话总数上限 |
| `-auth` | 空 | 可选的 HTTP Basic Auth，格式 `user:password` |
| `-data-dir` | 空 | 加密连接缓存目录（保存的 MySQL/Redis 连接），默认使用系统用户缓存目录下的 `sqlclient`（Windows 通常为 `%LocalAppData%\sqlclient`） |

示例：

```bash
./bin/sqlclient.exe -addr 127.0.0.1:7788 -read-only -max-rows 500 -query-timeout 15s
```

## 安全提示

- 默认只监听 `127.0.0.1`。不要在没有 `-auth` 的情况下暴露到公网或不可信网络：这个服务允许访问者通过服务器连接任意 MySQL、Redis。
- `-read-only` 只是辅助保护，不是安全边界（Redis 使用只读命令白名单，同样不可能覆盖所有模块命令）。真正的权限控制请使用 MySQL 只读账号或 Redis ACL 只读账号。
- 默认不保存密码：密码只存在于页面输入框、请求和服务进程内存中，不写入日志或响应。勾选“保存密码”后，服务端会把连接配置和密码整体用 AES-256-GCM 加密写入本地缓存文件（默认目录见 `-data-dir`，内含 `connections.dat` 和 `secret.key`），浏览器存储中不会保留密码；离开公共电脑前可取消勾选并重新连接，或删除该保存的连接。
- 默认拒绝跨源 API 请求，页面启用了严格 CSP（无外部资源、无内联脚本）；如需在局域网使用，请至少配置 `-auth user:password` 并放在可信网络中。

## 使用说明

- 顶部左上角按钮可收起/展开左侧栏；编辑区与结果区之间的分隔条可拖动，向上拖动会把结果区拉高（也可聚焦分隔条后用 `↑/↓` 或 `Shift+↑/↓` 调整）；侧栏收起状态与结果区高度比例会保存在当前浏览器。
- 点击左侧栏的“连接”按钮打开连接配置弹窗：可切换“保存的连接”（记录成功连接过的服务器的类型、主机、端口、用户名、默认库/Redis DB、TLS，保存在服务端的加密缓存文件中）、修改类型/主机/端口/用户名/密码/数据库/TLS 后点击“连接/切换连接”即可连接，成功后弹窗自动关闭；选中已保存条目后可点击“删除”；选择“（新连接）”会重置弹窗表单。弹窗可通过“关闭”按钮、点击遮罩或按 `Esc` 关闭。
- 密码框右侧的“显示/隐藏”可切换明文显示；勾选“保存密码”并成功连接后，密码会加密写入缓存文件，下次选择该连接时按需从服务端读取回填（不保存在浏览器 `localStorage`）。
- 连接后左侧对象面板只显示默认数据库（连接时填写的默认库）和通过“schema”按钮勾选的数据库；点击“schema”打开数据库多选弹窗（默认库固定勾选并标“默认”），勾选后即时刷新对象树，未选择时显示“未选择数据库”，切换/断开连接时清空勾选。展开数据库会按需加载表/视图和存储过程/函数，非空时显示“表 (N)”“存储过程 (N)”“函数 (N)”可折叠分组（默认折叠）；展开“表”分组后点击表名会自动在编辑器中生成 `SELECT * FROM \`库\`.\`表\` LIMIT 100`（不自动展开字段，点击表行右侧“字段”按钮可按需展开并加载字段列表）；展开存储过程/函数分组后点击名称自动执行 `SHOW CREATE PROCEDURE/FUNCTION` 查看定义。
- 连接 Redis 后左侧显示逻辑数据库 `db0`…（通过 `CONFIG GET databases` 获取，`CONFIG` 被禁用时回退为 16 个）；展开某个 DB 会按需用 `SCAN` 分页加载 Key（每页 100 个，可点击“加载更多”）。上方的“匹配模式”支持 `user:*` 等 glob 模式，回车或点击“刷新”重新加载。Key 行显示类型与 TTL，点击 Key 会在编辑器中生成对应的预览命令：字符串 `GET`、Hash `HGETALL`、列表 `LRANGE key 0 99`、集合 `SMEMBERS`、有序集合 `ZRANGE key 0 99 WITHSCORES`、Stream `XRANGE key - +`。
- 编辑器支持 `Ctrl/Cmd+Enter` 执行；有选中文本时只执行选中部分。`Tab` 插入两个空格缩进。
- Redis 连接下编辑器执行单条 Redis 命令，参数支持单/双引号与常用转义（如 `SET "my key" "hello world"`）；命令名提供自动提示；工具栏的“DB”下拉框选择目标数据库。
- 执行中的查询/命令可以点击“取消”，服务端会随请求上下文取消；服务端也按 `-query-timeout` 超时。
- 编辑器内置 SQL 提示：输入时自动提示 SQL 关键字、数据库名、当前库的表和已加载字段；支持 `db.` 列出表、`table.` 或别名 `u.` 列出字段；`↑/↓` 选择、`Enter`/`Tab` 确认、`Esc` 关闭，`Ctrl+Space` 手动触发（字符串和注释内不触发）。
- 结果区包含“结果 / 消息 / 历史”标签页；历史记录（含失败记录）保存在当前浏览器，最多 50 条，点击可回填到编辑器。
- 结果表格支持查看长文本全文、复制 CSV、下载 CSV；下载文件带 UTF-8 BOM（Excel 打开中文不乱码），复制内容不带 BOM。
- 大整数（`BIGINT`、`DECIMAL`）按原始文本显示，避免浏览器精度丢失；`NULL` 单独标记；非法 UTF-8 二进制显示为 `0x...` 十六进制（内容恰为合法 UTF-8 的二进制按文本显示）。
- 页面所有资源都内嵌在二进制中，不依赖 CDN 或外部网络。

## 限制

- 只支持单条语句：MySQL 不支持一次执行多条 SQL 或存储过程多结果集；Redis 每次只执行一条命令（不支持在命令里 `SELECT` 切库，也不支持 `SUBSCRIBE`/`PSUBSCRIBE`/`SSUBSCRIBE`/`MONITOR`、`AUTH`/`HELLO`/`QUIT`/`RESET` 等命令；切换 DB 请使用工具栏下拉框）。
- 不提供事务编辑界面、结果集编辑、SSH 隧道；关闭页面或重启服务后需重新连接，单个页面同时只维护一个活动会话。每个 Redis 会话/DB 使用单连接顺序执行命令，`MULTI`/`EXEC` 等状态命令请自行成对使用。
- 时间类型按 MySQL 返回的原始文本显示，不做时区转换。
- 单个会话最多同时为 16 个 MySQL 数据库或 Redis DB 建立独立连接池。
- Redis 命令回复由服务器一次性返回后再按 `-max-rows` 截断显示；`KEYS` 等全量命令可能阻塞服务器，请优先使用 `SCAN`。`-read-only` 对 Redis 是只读命令白名单，属于辅助保护；建议同时使用 Redis 只读 ACL 账号。
- 保存的连接与加密缓存只保存在运行服务的这台机器上，不会跨浏览器或设备同步；`connections.dat` 与 `secret.key` 在同一用户目录下，能避免明文落盘，但不能抵御能以同一用户身份读取文件的恶意程序。

## 开发与测试

```bash
gofmt -l .
node --check web/app.js
node --check web/suggest.js
node --check web/connections.js
go vet ./...
go test ./...
go build -o bin/sqlclient.exe ./cmd/sqlclient
```

核心层包含可选的真实 MySQL 集成测试，未设置 `MYSQL_TEST_DSN` 时自动跳过（已在 MySQL 8.4.8 上验证通过）：

```bash
MYSQL_TEST_DSN="user:password@tcp(127.0.0.1:3306)/mysql" go test ./internal/mysqlx -run TestIntegrationMySQL -v
```

Redis 核心层的单元测试使用 miniredis，无需外部 Redis 服务；也可以针对真实 Redis 运行可选的集成测试：

```bash
REDIS_TEST_ADDR="127.0.0.1:6379" go test ./internal/redisx -run TestIntegrationRedis -v
```
可选环境变量 `REDIS_TEST_USER`、`REDIS_TEST_PASSWORD`、`REDIS_TEST_DB`。

### 手工验证清单

1. 连接失败（错误密码/端口）时界面显示清晰错误。
2. 执行返回 `NULL`、中文、`BIGINT`、`DECIMAL`、二进制的查询，展示正确。
3. 查询超过 `-max-rows` 时出现截断提示且只渲染限定行数。
4. 执行 `INSERT/UPDATE/CREATE` 等语句显示影响行数；语法错误显示 MySQL 错误码与信息。
5. 执行 `SELECT SLEEP(60)` 后点击取消，查询中止；或设置较短 `-query-timeout` 验证超时。
6. 开启 `-read-only` 后写语句被 403 拦截。
7. 断开或删除会话后连接池关闭；空闲超时后会话被回收。
8. 浏览器开发者工具中确认无外部网络请求；默认不勾选“保存密码”时不保存密码，勾选后浏览器 `localStorage` 中仍无密码或连接缓存；检查 `-data-dir`（或默认缓存目录）下的 `connections.dat` 不包含明文密码、主机名、用户名等文本，重启服务后仍可回填并用“显示/隐藏”切换。
9. 展开数据库/表时字段列表按需加载；点击表名生成预览 SQL；复制与下载 CSV 内容正确、下载文件带 BOM 且中文无乱码。
10. 开启 `-auth` 后界面与 API 均要求 Basic Auth。
11. 输入 `sel` 出现关键字提示，`SELECT * FROM` 后加空格出现当前库表名提示，`table.` / 别名 `u.` 后出现字段提示，`Ctrl+Space` 可手动触发。
12. 保存两个不同主机的连接，在“保存的连接”中切换后确认连接目标与顶部状态栏显示正确，旧连接被关闭；密码保存/不保存和删除连接行为符合预期。
13. 点击顶部按钮收起/展开左侧栏；拖动编辑区与结果区之间的分隔条向上拉高结果区，刷新页面后布局状态仍保留。
14. 连接 Redis（含密码/ACL 用户名、DB 编号、TLS 模式组合）后顶部中间显示 `已连接 · Redis · host:port / dbN`；MySQL 显示 `已连接 · MySQL 版本 · user@host:port`（指定默认库时追加 `/ db`），断开后恢复“未连接”；错误密码或不可达端口显示清晰错误，且不会泄露密码。
15. Redis 执行 `SET/GET/HGETALL/LRANGE/ZRANGE ... WITHSCORES/INFO/SCAN` 等命令结果列与值正确；`GET` 不存在的 Key 显示 `NULL`；错误命令显示 Redis 错误信息（如 `WRONGTYPE`）。
16. Redis 左侧展开 DB 加载 Key，`匹配模式` 过滤、`加载更多` 分页、类型与 TTL 显示正确；点击 Key 生成预览命令并可在对应 DB 下执行。
17. 开启 `-read-only` 后 Redis 的 `SET/DEL/FLUSHDB` 被 403 拦截，`GET/SCAN/HGETALL/CONFIG GET` 可执行。
18. 同时保存 MySQL 与 Redis 连接，“保存的连接”中显示正确类型与标签，切换后端口/默认库/DB/密码回填正确；缓存文件中无明文；Redis 会话可正常断开与空闲回收。

详细设计见 [docs/technical-design.md](docs/technical-design.md)。
