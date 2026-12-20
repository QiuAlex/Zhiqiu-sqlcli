package dbx

import (
	"strconv"
	"strings"
)

const (
	defaultHost      = "127.0.0.1"
	defaultMySQLPort = 3306
	defaultRedisPort = 6379
	defaultMySQLTLS  = "preferred"
	defaultRedisTLS  = "false"
)

// ConnConfig holds the user-supplied connection settings for one session.
// Kind selects the backend; an empty kind means MySQL for backwards
// compatibility. Database is the MySQL schema or the Redis DB number.
type ConnConfig struct {
	Kind     string `json:"kind"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
	TLS      string `json:"tls"`
}

// Normalize returns a copy with kind-specific defaults applied and surrounding
// whitespace removed from non-secret fields.
func (c ConnConfig) Normalize() ConnConfig {
	out := c
	out.Kind = strings.ToLower(strings.TrimSpace(out.Kind))
	if out.Kind == "" {
		out.Kind = KindMySQL
	}
	out.Host = strings.TrimSpace(out.Host)
	if out.Host == "" {
		out.Host = defaultHost
	}
	if len(out.Host) >= 2 && strings.HasPrefix(out.Host, "[") && strings.HasSuffix(out.Host, "]") {
		out.Host = out.Host[1 : len(out.Host)-1]
	}
	if out.Port == 0 {
		if out.Kind == KindRedis {
			out.Port = defaultRedisPort
		} else {
			out.Port = defaultMySQLPort
		}
	}
	out.User = strings.TrimSpace(out.User)
	out.Database = strings.TrimSpace(out.Database)
	out.TLS = strings.ToLower(strings.TrimSpace(out.TLS))
	if out.TLS == "" {
		if out.Kind == KindRedis {
			out.TLS = defaultRedisTLS
		} else {
			out.TLS = defaultMySQLTLS
		}
	}
	return out
}

// Validate checks the normalized connection settings.
func (c ConnConfig) Validate() error {
	switch c.Kind {
	case KindMySQL:
		return c.validateMySQL()
	case KindRedis:
		return c.validateRedis()
	default:
		return &ValidationError{Field: "kind", Message: "连接类型必须是 mysql 或 redis"}
	}
}

func (c ConnConfig) validateCommon() error {
	if c.Host == "" || strings.ContainsAny(c.Host, " \t\r\n/\\") {
		return &ValidationError{Field: "host", Message: "主机名无效"}
	}
	if c.Port < 1 || c.Port > 65535 {
		return &ValidationError{Field: "port", Message: "端口必须在 1-65535 之间"}
	}
	if len(c.User) > 128 {
		return &ValidationError{Field: "user", Message: "用户名过长"}
	}
	return nil
}

func (c ConnConfig) validateMySQL() error {
	if err := c.validateCommon(); err != nil {
		return err
	}
	if c.User == "" {
		return &ValidationError{Field: "user", Message: "用户名不能为空"}
	}
	if len(c.Database) > 128 {
		return &ValidationError{Field: "database", Message: "数据库名过长"}
	}
	switch c.TLS {
	case "preferred", "false", "true", "skip-verify":
	default:
		return &ValidationError{Field: "tls", Message: "TLS 模式必须是 preferred、false、true 或 skip-verify"}
	}
	return nil
}

func (c ConnConfig) validateRedis() error {
	if err := c.validateCommon(); err != nil {
		return err
	}
	if c.Database != "" {
		if _, err := ParseRedisDB(c.Database); err != nil {
			return err
		}
	}
	switch c.TLS {
	case "false", "preferred", "true", "skip-verify":
	default:
		return &ValidationError{Field: "tls", Message: "TLS 模式必须是 false、true、preferred 或 skip-verify"}
	}
	return nil
}

// ParseRedisDB converts a Redis database setting ("3", "db3" or "") to its
// numeric index. An empty setting means DB 0.
func ParseRedisDB(value string) (int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, nil
	}
	trimmed := strings.TrimPrefix(strings.ToLower(value), "db")
	n, err := strconv.Atoi(trimmed)
	if err != nil || n < 0 || n > 255 {
		return 0, &ValidationError{Field: "database", Message: "Redis 数据库编号必须是 0-255 的整数"}
	}
	return n, nil
}

// RedisDBName returns the display name for a Redis database index, e.g. "db0".
func RedisDBName(index int) string {
	return "db" + strconv.Itoa(index)
}
