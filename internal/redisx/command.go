package redisx

import (
	"strconv"
	"strings"

	"sqlclient/internal/dbx"
)

// readOnlyCommands are top-level Redis commands allowed in -read-only mode.
// The list is an allowlist: everything not listed here is rejected.
var readOnlyCommands = map[string]bool{
	// keys / strings
	"GET": true, "MGET": true, "GETRANGE": true, "STRLEN": true, "LCS": true,
	"EXISTS": true, "TYPE": true, "TTL": true, "PTTL": true,
	"EXPIRETIME": true, "PEXPIRETIME": true, "KEYS": true, "SCAN": true,
	"RANDOMKEY": true, "DBSIZE": true, "DUMP": true,
	// bitmaps
	"GETBIT": true, "BITCOUNT": true, "BITPOS": true, "BITFIELD_RO": true,
	// hashes
	"HGET": true, "HMGET": true, "HGETALL": true, "HKEYS": true, "HVALS": true,
	"HLEN": true, "HEXISTS": true, "HSCAN": true, "HSTRLEN": true, "HRANDFIELD": true,
	// lists
	"LRANGE": true, "LLEN": true, "LINDEX": true, "LPOS": true,
	// sets
	"SMEMBERS": true, "SISMEMBER": true, "SMISMEMBER": true, "SCARD": true,
	"SSCAN": true, "SRANDMEMBER": true, "SDIFF": true, "SINTER": true,
	"SUNION": true, "SINTERCARD": true,
	// sorted sets
	"ZRANGE": true, "ZREVRANGE": true, "ZRANGEBYSCORE": true, "ZREVRANGEBYSCORE": true,
	"ZRANGEBYLEX": true, "ZREVRANGEBYLEX": true, "ZSCORE": true, "ZMSCORE": true,
	"ZCARD": true, "ZCOUNT": true, "ZLEXCOUNT": true, "ZRANK": true, "ZREVRANK": true,
	"ZSCAN": true, "ZRANDMEMBER": true, "ZDIFF": true, "ZINTER": true, "ZUNION": true,
	"ZINTERCARD": true,
	// streams
	"XLEN": true, "XRANGE": true, "XREVRANGE": true, "XPENDING": true, "XINFO": true,
	// hyperloglog / geo
	"PFCOUNT": true, "GEOPOS": true, "GEODIST": true, "GEOHASH": true,
	"GEOSEARCH": true, "GEORADIUS_RO": true, "GEORADIUSBYMEMBER_RO": true,
	// server / diagnostics
	"INFO": true, "TIME": true, "LASTSAVE": true, "PING": true, "ECHO": true,
	"COMMAND": true, "OBJECT": true, "MEMORY": true, "PUBSUB": true,
}

// readOnlySubcommands allows only read-only subcommands of commands that also
// have mutating forms (for example CONFIG GET is allowed, CONFIG SET is not).
var readOnlySubcommands = map[string]map[string]bool{
	"CLIENT":   {"INFO": true, "LIST": true, "GETNAME": true, "ID": true},
	"CONFIG":   {"GET": true},
	"SLOWLOG":  {"GET": true, "LEN": true},
	"LATENCY":  {"LATEST": true, "HISTORY": true, "GRAPH": true, "DOCTOR": true},
	"ACL":      {"WHOAMI": true, "LIST": true, "GETUSER": true, "CAT": true, "USERS": true},
	"CLUSTER":  {"INFO": true, "NODES": true, "KEYSLOT": true, "COUNTKEYSINSLOT": true, "GETKEYSINSLOT": true, "SLOTS": true, "SHARDS": true, "MYSHARDID": true, "LINKS": true},
	"FUNCTION": {"LIST": true, "STATS": true},
	"SCRIPT":   {"EXISTS": true},
}

// ParseCommand splits a single Redis command line into arguments. Arguments
// may be quoted with single or double quotes; backslash escapes are supported
// inside quotes. Newlines outside quotes are rejected so one request always
// maps to exactly one command.
func ParseCommand(input string) ([]string, error) {
	s := strings.TrimSpace(input)
	if s == "" {
		return nil, dbx.ErrEmptySQL
	}

	var (
		args  []string
		buf   strings.Builder
		inArg bool
		quote byte
	)
	flush := func() {
		if inArg {
			args = append(args, buf.String())
			buf.Reset()
			inArg = false
		}
	}

	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			if c == '\\' && i+1 < len(s) {
				next := s[i+1]
				switch next {
				case 'n':
					buf.WriteByte('\n')
					i++
				case 'r':
					buf.WriteByte('\r')
					i++
				case 't':
					buf.WriteByte('\t')
					i++
				case 'b':
					buf.WriteByte('\b')
					i++
				case 'a':
					buf.WriteByte('\a')
					i++
				case 'x':
					if i+3 < len(s) {
						if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
							buf.WriteByte(byte(v))
							i += 3
							continue
						}
					}
					buf.WriteByte(next)
					i++
				default:
					buf.WriteByte(next)
					i++
				}
				continue
			}
			buf.WriteByte(c)
			continue
		}

		switch c {
		case ' ', '\t', '\v', '\f':
			flush()
		case '\n', '\r':
			return nil, &dbx.ValidationError{Field: "command", Message: "一次只能执行一条 Redis 命令"}
		case '"', '\'':
			quote = c
			inArg = true
		case '\\':
			inArg = true
			if i+1 < len(s) {
				i++
				buf.WriteByte(s[i])
			} else {
				buf.WriteByte('\\')
			}
		default:
			inArg = true
			buf.WriteByte(c)
		}
	}
	if quote != 0 {
		return nil, &dbx.ValidationError{Field: "command", Message: "命令中的引号未闭合"}
	}
	flush()
	if len(args) == 0 {
		return nil, dbx.ErrEmptySQL
	}
	return args, nil
}

// CommandName returns the upper-cased command name of a parsed command.
func CommandName(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return strings.ToUpper(args[0])
}

// IsReadOnlyCommand reports whether the parsed command is on the read-only
// allowlist. It is a best-effort guard, not a security boundary.
func IsReadOnlyCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	cmd := CommandName(args)
	if readOnlyCommands[cmd] {
		return true
	}
	subs, ok := readOnlySubcommands[cmd]
	if !ok || len(args) < 2 {
		return false
	}
	return subs[strings.ToUpper(args[1])]
}

// unsupportedCommands would change connection or protocol state in ways the
// pooled web session cannot represent safely (pub/sub takes over the socket,
// SELECT desyncs the DB picker, AUTH belongs to the connection form).
var unsupportedCommands = map[string]string{
	"SUBSCRIBE":  "暂不支持 SUBSCRIBE（会占用连接）",
	"PSUBSCRIBE": "暂不支持 PSUBSCRIBE（会占用连接）",
	"SSUBSCRIBE": "暂不支持 SSUBSCRIBE（会占用连接）",
	"MONITOR":    "暂不支持 MONITOR（会占用连接）",
	"SELECT":     "请通过工具栏的数据库下拉框切换 Redis DB，不要在命令中执行 SELECT",
	"AUTH":       "请在连接表单中填写用户名和密码",
	"HELLO":      "暂不支持 HELLO 命令",
	"QUIT":       "请使用页面上的“断开”按钮",
	"RESET":      "暂不支持 RESET 命令",
}

// CheckSupportedCommand rejects commands that conflict with the session model.
func CheckSupportedCommand(args []string) error {
	if len(args) == 0 {
		return dbx.ErrEmptySQL
	}
	if reason, blocked := unsupportedCommands[CommandName(args)]; blocked {
		return &dbx.ValidationError{Field: "command", Message: reason}
	}
	return nil
}
