# sqlclient

一个简单的 MySQL Web 客户端：Go 单二进制内嵌网页，用来连接 MySQL、浏览库表结构、执行 SQL 和查看结果。面向本机单用户使用。

## 快速开始

需要 Go 1.26+。

```bash
go run ./cmd/sqlclient
```

然后打开 <http://127.0.0.1:8080>，填写 MySQL 地址、端口、用户名、密码（可选数据库与 TLS 模式），点击连接即可。

构建可执行文件：

```bash
go build -o bin/sqlclient.exe ./cmd/sqlclient
./bin/sqlclient.exe
```

## 启动参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `-addr` | `127.0.0.1:8080` | HTTP 监听地址 |
| `-read-only` | `false` | 只允许读语句（SELECT/SHOW/DESCRIBE/EXPLAIN/WITH 等） |
| `-max-rows` | `1000` | 单次查询最多返回的行数，超出会标记截断 |
| `-query-timeout` | `30s` | 单条查询超时时间 |
| `-session-idle` | `30m` | 会话空闲多久后自动关闭（回收器间隔随该值缩短，最短 1 秒） |
| `-max-sessions` | `20` | 同时存在的最大会话数 |
| `-auth` | 空 | 可选的 HTTP Basic Auth，格式 `user:password` |

示例：

```bash
./bin/sqlclient.exe -addr 127.0.0.1:8080 -read-only -max-rows 500 -query-timeout 15s
```

## 安全提示

- 默认只监听 `127.0.0.1`。不要在没有 `-auth` 的情况下暴露到公网或不可信网络：这个服务允许访问者通过服务器连接任意 MySQL。
- `-read-only` 只是辅助保护，不是安全边界。真正的权限控制请使用 MySQL 只读账号。
- 密码只保存在服务进程内存中，不写入磁盘、日志或响应；浏览器也不会保存密码。
- 默认拒绝跨源 API 请求，页面启用了严格 CSP（无外部资源、无内联脚本）；如需在局域网使用，请至少配置 `-auth user:password` 并放在可信网络中。

## 使用说明

- 连接后左侧显示数据库列表，展开数据库会按需加载表和视图，点击表名会自动在编辑器中生成 `SELECT * FROM \`库\`.\`表\` LIMIT 100` 并展开字段列表。
- 编辑器支持 `Ctrl/Cmd+Enter` 执行；有选中文本时只执行选中部分。`Tab` 插入两个空格缩进。
- 执行中的查询可以点击“取消”，服务端会随请求上下文取消查询。
- 编辑器内置 SQL 提示：输入时自动提示 SQL 关键字、数据库名、当前库的表和已加载字段；支持 `db.` 列出表、`table.` 或别名 `u.` 列出字段；`↑/↓` 选择、`Enter`/`Tab` 确认、`Esc` 关闭，`Ctrl+Space` 手动触发（字符串和注释内不触发）。
- 结果区包含“结果 / 消息 / 历史”标签页；历史记录（含失败记录）保存在当前浏览器，最多 50 条，点击可回填到编辑器。
- 结果表格支持查看长文本全文、复制 CSV、下载 CSV；下载文件带 UTF-8 BOM（Excel 打开中文不乱码），复制内容不带 BOM。
- 大整数（`BIGINT`、`DECIMAL`）按原始文本显示，避免浏览器精度丢失；`NULL` 单独标记；非法 UTF-8 二进制显示为 `0x...` 十六进制（内容恰为合法 UTF-8 的二进制按文本显示）。
- 页面所有资源都内嵌在二进制中，不依赖 CDN 或外部网络。

## 限制

- 只支持单条 SQL 语句，不支持一次执行多条语句或存储过程多结果集。
- 不提供事务编辑界面、结果集编辑、SSH 隧道；关闭页面或重启服务后需重新连接，单个页面同时只维护一个活动会话。
- 时间类型按 MySQL 返回的原始文本显示，不做时区转换。
- 单个会话最多同时为 16 个数据库建立独立连接池。

## 开发与测试

```bash
gofmt -l .
node --check web/app.js
node --check web/suggest.js
go vet ./...
go test ./...
go build -o bin/sqlclient.exe ./cmd/sqlclient
```

核心层包含可选的真实 MySQL 集成测试，未设置 `MYSQL_TEST_DSN` 时自动跳过（已在 MySQL 8.4.8 上验证通过）：

```bash
MYSQL_TEST_DSN="user:password@tcp(127.0.0.1:3306)/mysql" go test ./internal/mysqlx -run TestIntegrationMySQL -v
```

### 手工验证清单

1. 连接失败（错误密码/端口）时界面显示清晰错误。
2. 执行返回 `NULL`、中文、`BIGINT`、`DECIMAL`、二进制的查询，展示正确。
3. 查询超过 `-max-rows` 时出现截断提示且只渲染限定行数。
4. 执行 `INSERT/UPDATE/CREATE` 等语句显示影响行数；语法错误显示 MySQL 错误码与信息。
5. 执行 `SELECT SLEEP(60)` 后点击取消，查询中止；或设置较短 `-query-timeout` 验证超时。
6. 开启 `-read-only` 后写语句被 403 拦截。
7. 断开或删除会话后连接池关闭；空闲超时后会话被回收。
8. 浏览器开发者工具中确认无外部网络请求，密码未出现在 `localStorage`。
9. 展开数据库/表时字段列表按需加载；点击表名生成预览 SQL；复制与下载 CSV 内容正确、下载文件带 BOM 且中文无乱码。
10. 开启 `-auth` 后界面与 API 均要求 Basic Auth。
11. 输入 `sel` 出现关键字提示，`SELECT * FROM ` 后出现当前库表名提示，`table.` / 别名 `u.` 后出现字段提示，`Ctrl+Space` 可手动触发。

详细设计见 [docs/technical-design.md](docs/technical-design.md)。
