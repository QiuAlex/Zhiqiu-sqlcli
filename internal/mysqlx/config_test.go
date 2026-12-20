package mysqlx

import (
	"net"
	"strconv"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestConnConfigNormalizeAndValidate(t *testing.T) {
	cases := []struct {
		name    string
		in      ConnConfig
		wantErr bool
	}{
		{name: "defaults", in: ConnConfig{User: "root"}, wantErr: false},
		{name: "ipv6 brackets", in: ConnConfig{Host: "[::1]", User: "root"}, wantErr: false},
		{name: "missing user", in: ConnConfig{Host: "localhost"}, wantErr: true},
		{name: "bad port", in: ConnConfig{User: "root", Port: 70000}, wantErr: true},
		{name: "negative port", in: ConnConfig{User: "root", Port: -1}, wantErr: true},
		{name: "bad tls", in: ConnConfig{User: "root", TLS: "insecure"}, wantErr: true},
		{name: "host with slash", in: ConnConfig{Host: "a/b", User: "root"}, wantErr: true},
		{name: "host with space", in: ConnConfig{Host: "a b", User: "root"}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := tc.in.Normalize()
			err := cfg.Validate()
			if tc.wantErr && err == nil {
				t.Fatalf("expected validation error, got nil (normalized: %+v)", cfg)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

func TestConnConfigNormalizeDefaults(t *testing.T) {
	cfg := ConnConfig{User: " root ", Database: " app ", TLS: " PREFERRED "}.Normalize()
	if cfg.Host != "127.0.0.1" {
		t.Fatalf("host = %q, want 127.0.0.1", cfg.Host)
	}
	if cfg.Port != 3306 {
		t.Fatalf("port = %d, want 3306", cfg.Port)
	}
	if cfg.User != "root" || cfg.Database != "app" {
		t.Fatalf("user/database not trimmed: %q / %q", cfg.User, cfg.Database)
	}
	if cfg.TLS != "preferred" {
		t.Fatalf("tls = %q, want preferred", cfg.TLS)
	}
}

func TestConnConfigDSN(t *testing.T) {
	cfg := ConnConfig{
		Host:     "db.example.com",
		Port:     3307,
		User:     "app",
		Password: "p@ss:word/?#",
		Database: "ignored-default",
		TLS:      "preferred",
	}.Normalize()

	dsn, err := DSNString(cfg, "app_db")
	if err != nil {
		t.Fatalf("DSNString: %v", err)
	}
	parsed, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN(%q): %v", dsn, err)
	}
	if parsed.User != "app" || parsed.Passwd != "p@ss:word/?#" {
		t.Fatalf("credentials round-trip failed: user=%q pass=%q", parsed.User, parsed.Passwd)
	}
	host, port, err := net.SplitHostPort(parsed.Addr)
	if err != nil {
		t.Fatalf("addr %q: %v", parsed.Addr, err)
	}
	if host != "db.example.com" || port != strconv.Itoa(3307) {
		t.Fatalf("addr = %q, want db.example.com:3307", parsed.Addr)
	}
	if parsed.DBName != "app_db" {
		t.Fatalf("db = %q, want app_db", parsed.DBName)
	}
	if parsed.TLSConfig != "preferred" {
		t.Fatalf("tls = %q, want preferred", parsed.TLSConfig)
	}
	if parsed.Collation != "utf8mb4_general_ci" {
		t.Fatalf("collation = %q, want utf8mb4_general_ci", parsed.Collation)
	}
	if parsed.MultiStatements {
		t.Fatal("MultiStatements must stay disabled")
	}
	if parsed.ParseTime {
		t.Fatal("ParseTime must stay disabled so dates keep server text")
	}
	if !parsed.AllowNativePasswords || !parsed.CheckConnLiveness {
		t.Fatal("expected AllowNativePasswords and CheckConnLiveness")
	}
	if parsed.Timeout <= 0 {
		t.Fatal("expected a dial timeout")
	}
}

func TestConnConfigDSNOverrideDatabase(t *testing.T) {
	cfg := ConnConfig{User: "root", Database: "base"}.Normalize()
	cfg1, err := DSN(cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg1.DBName != "" {
		t.Fatalf("empty database override got %q", cfg1.DBName)
	}
	cfg2, err := DSN(cfg, "other")
	if err != nil {
		t.Fatal(err)
	}
	if cfg2.DBName != "other" {
		t.Fatalf("database override got %q", cfg2.DBName)
	}
	if cfg1 == cfg2 {
		t.Fatal("DSN must return a fresh config each call")
	}
}

func TestValidationHelpers(t *testing.T) {
	if err := validateDatabaseName(""); err == nil {
		t.Fatal("empty database must be rejected")
	}
	if err := validateDatabaseName("good_db"); err != nil {
		t.Fatalf("valid database rejected: %v", err)
	}
	if err := validateTableName(""); err == nil {
		t.Fatal("empty table must be rejected")
	}
	if err := validateTableName("t"); err != nil {
		t.Fatalf("valid table rejected: %v", err)
	}
	if err := validateSQL("  \n\t "); err != ErrEmptySQL {
		t.Fatalf("blank SQL error = %v, want ErrEmptySQL", err)
	}
	if err := validateSQL("SELECT 1"); err != nil {
		t.Fatalf("valid SQL rejected: %v", err)
	}
}
