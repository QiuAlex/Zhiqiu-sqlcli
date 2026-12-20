// Package redisx implements the Redis backend: connection management, command
// parsing/execution, key browsing and reply formatting.
package redisx

import (
	"crypto/tls"
	"net"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"

	"sqlclient/internal/dbx"
)

const (
	defaultDialTimeout = 10 * time.Second
)

// options builds a fresh go-redis configuration bound to one Redis database.
func options(cfg dbx.ConnConfig, db int) *redis.Options {
	opts := &redis.Options{
		Addr:     net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Username: cfg.User,
		Password: cfg.Password,
		DB:       db,
		// RESP2 keeps generic command replies predictable (arrays, strings,
		// integers) across Redis versions.
		Protocol: 2,
		// Timeouts and cancellation are driven by the request context instead
		// of fixed socket timeouts, so long user commands obey -query-timeout.
		DialTimeout:           defaultDialTimeout,
		DialerRetries:         1,
		MaxRetries:            -1,
		ReadTimeout:           -1,
		WriteTimeout:          -1,
		ContextTimeoutEnabled: true,
		PoolSize:              1,
		MinIdleConns:          0,
		ConnMaxIdleTime:       5 * time.Minute,
		ConnMaxLifetime:       30 * time.Minute,
	}
	if tlsConfig := tlsConfigFor(cfg); tlsConfig != nil {
		opts.TLSConfig = tlsConfig
	}
	return opts
}

func tlsConfigFor(cfg dbx.ConnConfig) *tls.Config {
	switch cfg.TLS {
	case "", "false":
		return nil
	case "skip-verify":
		return &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}
	default: // "true", "preferred"
		return &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	}
}

func openClient(cfg dbx.ConnConfig, db int) *redis.Client {
	return redis.NewClient(options(cfg, db))
}
