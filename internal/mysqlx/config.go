package mysqlx

import (
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

// ConnConfig holds the user-supplied MySQL connection settings for one session.
type ConnConfig struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	User     string `json:"user"`
	Password string `json:"password"`
	Database string `json:"database"`
	TLS      string `json:"tls"`
}

// ValidationError reports invalid connection input.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

const (
	defaultHost        = "127.0.0.1"
	defaultPort        = 3306
	defaultTLS         = "preferred"
	defaultDialTimeout = 10 * time.Second
	defaultIOTimeout   = 10 * time.Second
)

// Normalize returns a copy with defaults applied and surrounding whitespace
// removed from non-secret fields.
func (c ConnConfig) Normalize() ConnConfig {
	out := c
	out.Host = strings.TrimSpace(out.Host)
	if out.Host == "" {
		out.Host = defaultHost
	}
	if len(out.Host) >= 2 && strings.HasPrefix(out.Host, "[") && strings.HasSuffix(out.Host, "]") {
		out.Host = out.Host[1 : len(out.Host)-1]
	}
	if out.Port == 0 {
		out.Port = defaultPort
	}
	out.User = strings.TrimSpace(out.User)
	out.Database = strings.TrimSpace(out.Database)
	out.TLS = strings.ToLower(strings.TrimSpace(out.TLS))
	if out.TLS == "" {
		out.TLS = defaultTLS
	}
	return out
}

// Validate checks the normalized connection settings.
func (c ConnConfig) Validate() error {
	if c.Host == "" || strings.ContainsAny(c.Host, " \t\r\n/\\") {
		return &ValidationError{Field: "host", Message: "主机名无效"}
	}
	if c.Port < 1 || c.Port > 65535 {
		return &ValidationError{Field: "port", Message: "端口必须在 1-65535 之间"}
	}
	if c.User == "" {
		return &ValidationError{Field: "user", Message: "用户名不能为空"}
	}
	if len(c.User) > 128 {
		return &ValidationError{Field: "user", Message: "用户名过长"}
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

// DSN builds a driver configuration bound to the given database (may be empty).
// The returned value is a fresh clone and safe for the caller to mutate.
func (c ConnConfig) DSN(database string) (*mysql.Config, error) {
	cfg := mysql.NewConfig()
	cfg.User = c.User
	cfg.Passwd = c.Password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	cfg.DBName = database
	cfg.Collation = "utf8mb4_general_ci"
	cfg.TLSConfig = c.TLS
	cfg.Timeout = defaultDialTimeout
	cfg.WriteTimeout = defaultIOTimeout
	cfg.AllowNativePasswords = true
	cfg.CheckConnLiveness = true
	cfg.MultiStatements = false
	cfg.ParseTime = false
	return cfg, nil
}

// DSNString returns the formatted DSN for diagnostics-free construction and
// tests. Callers should prefer DSN.
func (c ConnConfig) DSNString(database string) (string, error) {
	cfg, err := c.DSN(database)
	if err != nil {
		return "", err
	}
	return cfg.FormatDSN(), nil
}

func validateDatabaseName(name string) error {
	if name == "" {
		return &ValidationError{Field: "database", Message: "数据库名不能为空"}
	}
	if len(name) > 128 || strings.ContainsRune(name, 0) {
		return &ValidationError{Field: "database", Message: "数据库名无效"}
	}
	return nil
}

func validateTableName(name string) error {
	if name == "" {
		return &ValidationError{Field: "table", Message: "表名不能为空"}
	}
	if len(name) > 256 || strings.ContainsRune(name, 0) {
		return &ValidationError{Field: "table", Message: "表名无效"}
	}
	return nil
}

func validateSQL(sql string) error {
	if strings.TrimSpace(sql) == "" {
		return ErrEmptySQL
	}
	return nil
}
