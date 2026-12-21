package dbx

import (
	"errors"
	"testing"
)

func TestConnConfigNormalizeDefaults(t *testing.T) {
	mysqlCfg := ConnConfig{User: "root"}.Normalize()
	if mysqlCfg.Kind != KindMySQL || mysqlCfg.Host != "127.0.0.1" || mysqlCfg.Port != 3306 || mysqlCfg.TLS != "preferred" {
		t.Fatalf("unexpected MySQL defaults: %+v", mysqlCfg)
	}

	redisCfg := ConnConfig{Kind: " REDIS ", Host: " cache.local "}.Normalize()
	if redisCfg.Kind != KindRedis || redisCfg.Host != "cache.local" || redisCfg.Port != 6379 || redisCfg.TLS != "false" {
		t.Fatalf("unexpected Redis defaults: %+v", redisCfg)
	}
}

func TestConnConfigValidate(t *testing.T) {
	cases := []struct {
		name    string
		in      ConnConfig
		wantErr bool
	}{
		{name: "mysql default", in: ConnConfig{User: "root"}},
		{name: "mysql missing user", in: ConnConfig{Host: "localhost"}, wantErr: true},
		{name: "mysql bad tls", in: ConnConfig{User: "root", TLS: "insecure"}, wantErr: true},
		{name: "mysql bad database", in: ConnConfig{User: "root", Database: string(make([]byte, 129))}, wantErr: true},
		{name: "redis no user", in: ConnConfig{Kind: KindRedis}, wantErr: false},
		{name: "redis default db", in: ConnConfig{Kind: KindRedis, Database: "0"}, wantErr: false},
		{name: "redis db prefix", in: ConnConfig{Kind: KindRedis, Database: "db15"}, wantErr: false},
		{name: "redis db too large", in: ConnConfig{Kind: KindRedis, Database: "256"}, wantErr: true},
		{name: "redis db not a number", in: ConnConfig{Kind: KindRedis, Database: "main"}, wantErr: true},
		{name: "redis bad tls", in: ConnConfig{Kind: KindRedis, TLS: "maybe"}, wantErr: true},
		{name: "unknown kind", in: ConnConfig{Kind: "mongo", User: "root"}, wantErr: true},
		{name: "bad port", in: ConnConfig{Kind: KindRedis, Port: 70000}, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.in.Normalize().Validate()
			if tc.wantErr && err == nil {
				t.Fatal("expected validation error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected validation error: %v", err)
			}
			if err != nil {
				var verr *ValidationError
				if !errors.As(err, &verr) {
					t.Fatalf("error %v is not *ValidationError", err)
				}
			}
		})
	}
}

func TestParseRedisDB(t *testing.T) {
	cases := []struct {
		in      string
		want    int
		wantErr bool
	}{
		{"", 0, false},
		{"0", 0, false},
		{" 7 ", 7, false},
		{"db3", 3, false},
		{"DB9", 9, false},
		{"-1", 0, true},
		{"16x", 0, true},
		{"256", 0, true},
		{"db", 0, true},
	}
	for _, tc := range cases {
		got, err := ParseRedisDB(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Fatalf("ParseRedisDB(%q) expected error, got %d", tc.in, got)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Fatalf("ParseRedisDB(%q) = %d, %v; want %d", tc.in, got, err, tc.want)
		}
	}
	if RedisDBName(3) != "db3" {
		t.Fatalf("RedisDBName(3) = %q", RedisDBName(3))
	}
}

func TestDialErrorDefaultKind(t *testing.T) {
	err := &DialError{Err: errors.New("refused")}
	if got := err.Error(); got != "cannot connect to MySQL: refused" {
		t.Fatalf("DialError message = %q", got)
	}
	redisErr := &DialError{Kind: "Redis", Err: errors.New("refused")}
	if got := redisErr.Error(); got != "cannot connect to Redis: refused" {
		t.Fatalf("Redis DialError message = %q", got)
	}
}
