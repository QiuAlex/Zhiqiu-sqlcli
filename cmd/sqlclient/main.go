// Command sqlclient runs a small local database web client: an HTTP server
// that serves an embedded browser UI and forwards SQL commands to MySQL and
// Redis sessions.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"sqlclient/internal/connstore"
	"sqlclient/internal/dbx"
	"sqlclient/internal/httpapi"
	"sqlclient/internal/mysqlx"
	"sqlclient/internal/redisx"
	"sqlclient/web"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	var (
		addr         = flag.String("addr", "127.0.0.1:7788", "HTTP listen address")
		readOnly     = flag.Bool("read-only", false, "allow only read-only SQL statements and Redis commands")
		maxRows      = flag.Int("max-rows", 1000, "maximum rows returned per query")
		queryTimeout = flag.Duration("query-timeout", 30*time.Second, "maximum duration of a single query or command")
		sessionIdle  = flag.Duration("session-idle", 30*time.Minute, "idle time after which a database session is closed")
		maxSessions  = flag.Int("max-sessions", 20, "maximum concurrent MySQL and Redis sessions")
		auth         = flag.String("auth", "", "optional HTTP Basic Auth credentials in user:password form")
		dataDir      = flag.String("data-dir", "", "directory for the encrypted saved-connections cache (default: OS user cache dir / sqlclient)")
	)
	flag.Parse()

	if *maxRows <= 0 {
		return errors.New("-max-rows must be greater than 0")
	}
	if *queryTimeout <= 0 {
		return errors.New("-query-timeout must be greater than 0")
	}
	if *sessionIdle <= 0 {
		return errors.New("-session-idle must be greater than 0")
	}
	if *maxSessions <= 0 {
		return errors.New("-max-sessions must be greater than 0")
	}

	authUser, authPass, err := parseAuth(*auth)
	if err != nil {
		return err
	}

	storeDir := *dataDir
	if storeDir == "" {
		cacheDir, err := os.UserCacheDir()
		if err != nil {
			return fmt.Errorf("resolve user cache dir: %w", err)
		}
		storeDir = filepath.Join(cacheDir, "sqlclient")
	}
	connStore, err := connstore.Open(storeDir)
	if err != nil {
		return fmt.Errorf("open encrypted connection cache: %w", err)
	}
	log.Printf("encrypted connection cache: %s", storeDir)

	limiter := dbx.NewSessionLimiter(*maxSessions)
	mysqlMgr := mysqlx.NewManager(mysqlx.ManagerOptions{
		MaxSessions: *maxSessions,
		Limiter:     limiter,
		SessionIdle: *sessionIdle,
		MaxRows:     *maxRows,
	})
	defer mysqlMgr.CloseAll()

	redisMgr := redisx.NewManager(redisx.ManagerOptions{
		MaxSessions: *maxSessions,
		Limiter:     limiter,
		SessionIdle: *sessionIdle,
		MaxRows:     *maxRows,
	})
	defer redisMgr.CloseAll()

	api := httpapi.New(httpapi.Config{
		MySQL:          mysqlMgr,
		Redis:          redisMgr,
		Connections:    connStore,
		StaticFS:       web.FS,
		ReadOnly:       *readOnly,
		AuthUser:       authUser,
		AuthPass:       authPass,
		MaxRows:        *maxRows,
		MaxSQLLength:   256 * 1024,
		QueryTimeout:   *queryTimeout,
		ConnectTimeout: 10 * time.Second,
	})

	srv := &http.Server{
		Addr:              *addr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	reapInterval := time.Minute
	if *sessionIdle < reapInterval {
		reapInterval = *sessionIdle
	}
	if reapInterval < time.Second {
		reapInterval = time.Second
	}
	go mysqlMgr.RunIdleReaper(ctx, reapInterval)
	go redisMgr.RunIdleReaper(ctx, reapInterval)

	if isPublicListenAddr(*addr) && authUser == "" {
		log.Printf("warning: listening on a non-loopback address without -auth; anyone who can reach this port can use database credentials through this server")
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("sqlclient listening on http://%s", displayAddr(*addr))
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		log.Printf("shutting down")
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http server: %w", err)
		}
		return nil
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		_ = srv.Close()
		return fmt.Errorf("http shutdown: %w", err)
	}
	return nil
}

func parseAuth(value string) (user, pass string, err error) {
	if value == "" {
		return "", "", nil
	}
	user, pass, ok := strings.Cut(value, ":")
	if !ok || user == "" {
		return "", "", errors.New("-auth must be in user:password form")
	}
	return user, pass, nil
}

func isPublicListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true
	}
	if host == "" {
		return true
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

func displayAddr(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}
