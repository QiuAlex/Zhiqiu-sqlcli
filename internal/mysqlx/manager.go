package mysqlx

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"

	"sqlclient/internal/dbx"
)

// ManagerOptions configures a Manager.
type ManagerOptions struct {
	MaxSessions int
	// Limiter optionally shares the session budget across backends; when nil
	// the manager uses a private limiter of MaxSessions.
	Limiter     *dbx.SessionLimiter
	SessionIdle time.Duration
	MaxRows     int
}

// Manager owns all live MySQL sessions.
type Manager struct {
	opts    ManagerOptions
	limiter *dbx.SessionLimiter

	mu       sync.Mutex
	sessions map[string]*Session

	// now is injectable for tests.
	now func() time.Time
}

// NewManager creates a Manager. Zero or negative options fall back to safe
// defaults.
func NewManager(opts ManagerOptions) *Manager {
	if opts.MaxSessions <= 0 {
		opts.MaxSessions = 20
	}
	if opts.SessionIdle <= 0 {
		opts.SessionIdle = 30 * time.Minute
	}
	if opts.MaxRows <= 0 {
		opts.MaxRows = 1000
	}
	limiter := opts.Limiter
	if limiter == nil {
		limiter = dbx.NewSessionLimiter(opts.MaxSessions)
	}
	return &Manager{
		opts:     opts,
		limiter:  limiter,
		sessions: make(map[string]*Session),
		now:      time.Now,
	}
}

// Connect opens and verifies a MySQL connection, creates a session and returns
// its public info. Passwords stay in memory only.
func (m *Manager) Connect(ctx context.Context, cfg ConnConfig) (SessionInfo, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return SessionInfo{}, err
	}
	if cfg.Kind != dbx.KindMySQL {
		return SessionInfo{}, &ValidationError{Field: "kind", Message: "MySQL 后端只接受 mysql 连接"}
	}

	mysqlCfg, err := DSN(cfg, cfg.Database)
	if err != nil {
		return SessionInfo{}, &DialError{Err: err}
	}
	db, err := openPool(mysqlCfg)
	if err != nil {
		return SessionInfo{}, &DialError{Err: err}
	}

	cleanup := func() { _ = db.Close() }

	if err := db.PingContext(ctx); err != nil {
		cleanup()
		return SessionInfo{}, classifyConnectError(err)
	}

	var version string
	if err := db.QueryRowContext(ctx, "SELECT VERSION()").Scan(&version); err != nil {
		cleanup()
		return SessionInfo{}, classifyConnectError(err)
	}

	id, err := newSessionID()
	if err != nil {
		cleanup()
		return SessionInfo{}, fmt.Errorf("generate session id: %w", err)
	}

	s := &Session{
		id:            id,
		cfg:           cfg,
		serverVersion: version,
		root:          db,
		pools:         make(map[string]*sql.DB),
	}
	s.touch()

	if !m.limiter.Acquire() {
		s.Close()
		return SessionInfo{}, ErrTooManySessions
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()

	return SessionInfo{
		SessionID:     id,
		Kind:          dbx.KindMySQL,
		ServerVersion: version,
		Database:      cfg.Database,
	}, nil
}

func classifyConnectError(err error) error {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	return &DialError{Err: err}
}

func newSessionID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}

func openPool(cfg *mysql.Config) (*sql.DB, error) {
	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(30 * time.Minute)
	return db, nil
}

func (m *Manager) get(id string) (*Session, bool) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	m.mu.Unlock()
	if ok {
		s.touch()
	}
	return s, ok
}

// Disconnect closes a session and its connection pools. It reports whether the
// session existed.
func (m *Manager) Disconnect(id string) bool {
	m.mu.Lock()
	s, ok := m.sessions[id]
	if ok {
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	if ok {
		m.limiter.Release()
		s.Close()
	}
	return ok
}

// Databases lists schemas visible to the session user.
func (m *Manager) Databases(ctx context.Context, id string) ([]string, error) {
	s, ok := m.get(id)
	if !ok {
		return nil, ErrSessionNotFound
	}
	return s.Databases(ctx)
}

// Tables lists tables and views in a schema.
func (m *Manager) Tables(ctx context.Context, id, db string) ([]TableInfo, error) {
	s, ok := m.get(id)
	if !ok {
		return nil, ErrSessionNotFound
	}
	return s.Tables(ctx, db)
}

// Columns lists columns of a table.
func (m *Manager) Columns(ctx context.Context, id, db, table string) ([]ColumnInfo, error) {
	s, ok := m.get(id)
	if !ok {
		return nil, ErrSessionNotFound
	}
	return s.Columns(ctx, db, table)
}

// Routines lists stored procedures and functions in a schema.
func (m *Manager) Routines(ctx context.Context, id, db string) ([]RoutineInfo, error) {
	s, ok := m.get(id)
	if !ok {
		return nil, ErrSessionNotFound
	}
	return s.Routines(ctx, db)
}

// Query executes one SQL statement in the session.
func (m *Manager) Query(ctx context.Context, id string, req QueryRequest, readOnly bool) (QueryResult, error) {
	s, ok := m.get(id)
	if !ok {
		return QueryResult{}, ErrSessionNotFound
	}
	req.SQL = strings.TrimSpace(req.SQL)
	req.Database = strings.TrimSpace(req.Database)
	return s.Execute(ctx, req, readOnly, m.opts.MaxRows)
}

// closeIdle removes and closes sessions idle longer than the configured limit.
func (m *Manager) closeIdle(now time.Time) int {
	cutoff := now.Add(-m.opts.SessionIdle).UnixNano()
	m.mu.Lock()
	var stale []*Session
	for id, s := range m.sessions {
		if s.lastUsed.Load() < cutoff {
			delete(m.sessions, id)
			stale = append(stale, s)
		}
	}
	m.mu.Unlock()
	for _, s := range stale {
		m.limiter.Release()
		s.Close()
	}
	return len(stale)
}

// CloseIdle closes sessions that have been unused for longer than the idle timeout.
func (m *Manager) CloseIdle(context.Context) {
	m.closeIdle(m.now())
}

// RunIdleReaper periodically closes idle sessions until ctx is cancelled.
func (m *Manager) RunIdleReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.CloseIdle(ctx)
		}
	}
}

// CloseAll closes every live session.
func (m *Manager) CloseAll() {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for id, s := range m.sessions {
		sessions = append(sessions, s)
		delete(m.sessions, id)
	}
	m.mu.Unlock()
	for _, s := range sessions {
		m.limiter.Release()
		s.Close()
	}
}

// sessionCount is used by tests.
func (m *Manager) sessionCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.sessions)
}

var _ Backend = (*Manager)(nil)
