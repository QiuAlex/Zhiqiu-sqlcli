package mysqlx

import (
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
)

const (
	defaultDialTimeout = 10 * time.Second
	defaultIOTimeout   = 10 * time.Second
)

// DSN builds a driver configuration bound to the given database (may be empty).
// The returned value is a fresh clone and safe for the caller to mutate.
func DSN(cfg ConnConfig, database string) (*mysql.Config, error) {
	out := mysql.NewConfig()
	out.User = cfg.User
	out.Passwd = cfg.Password
	out.Net = "tcp"
	out.Addr = net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	out.DBName = database
	out.Collation = "utf8mb4_general_ci"
	out.TLSConfig = cfg.TLS
	out.Timeout = defaultDialTimeout
	out.WriteTimeout = defaultIOTimeout
	out.AllowNativePasswords = true
	out.CheckConnLiveness = true
	out.MultiStatements = false
	out.ParseTime = false
	return out, nil
}

// DSNString returns the formatted DSN for diagnostics-free construction and
// tests. Callers should prefer DSN.
func DSNString(cfg ConnConfig, database string) (string, error) {
	driverCfg, err := DSN(cfg, database)
	if err != nil {
		return "", err
	}
	return driverCfg.FormatDSN(), nil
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
