package redisx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"

	"sqlclient/internal/dbx"
)

const maxPoolsPerSession = 16

// ReplyError wraps an error reply returned by the Redis server (for example
// WRONGTYPE or an unknown command) as opposed to a network failure.
type ReplyError struct {
	Message string
}

func (e *ReplyError) Error() string { return e.Message }

// ManagerOptions configures a Manager.
type ManagerOptions struct {
	MaxSessions int
	// Limiter optionally shares the session budget across backends; when nil
	// the manager uses a private limiter of MaxSessions.
	Limiter     *dbx.SessionLimiter
	SessionIdle time.Duration
	MaxRows     int
}

// Manager owns all live Redis sessions.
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

// Connect opens and verifies a Redis connection, creates a session and returns
// its public info. Passwords stay in memory only.
func (m *Manager) Connect(ctx context.Context, cfg dbx.ConnConfig) (dbx.SessionInfo, error) {
	cfg = cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return dbx.SessionInfo{}, err
	}
	if cfg.Kind != dbx.KindRedis {
		return dbx.SessionInfo{}, &dbx.ValidationError{Field: "kind", Message: "Redis 后端只接受 redis 连接"}
	}
	defaultDB, err := dbx.ParseRedisDB(cfg.Database)
	if err != nil {
		return dbx.SessionInfo{}, err
	}

	client := openClient(cfg, defaultDB)
	cleanup := func() { _ = client.Close() }

	if err := client.Ping(ctx).Err(); err != nil {
		cleanup()
		return dbx.SessionInfo{}, classifyConnectError(ctx, err)
	}
	version := fetchServerVersion(ctx, client)

	id, err := newSessionID()
	if err != nil {
		cleanup()
		return dbx.SessionInfo{}, fmt.Errorf("generate session id: %w", err)
	}

	s := &Session{
		id:            id,
		cfg:           cfg,
		defaultDB:     defaultDB,
		serverVersion: version,
		root:          client,
		clients:       make(map[int]*redis.Client),
	}
	s.touch()

	if !m.limiter.Acquire() {
		s.Close()
		return dbx.SessionInfo{}, dbx.ErrTooManySessions
	}
	m.mu.Lock()
	m.sessions[id] = s
	m.mu.Unlock()

	return dbx.SessionInfo{
		SessionID:     id,
		Kind:          dbx.KindRedis,
		ServerVersion: version,
		Database:      dbx.RedisDBName(defaultDB),
	}, nil
}

func fetchServerVersion(ctx context.Context, client *redis.Client) string {
	info, err := client.Info(ctx, "server").Result()
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "redis_version:") {
			return strings.TrimSpace(strings.TrimPrefix(line, "redis_version:"))
		}
	}
	return ""
}

func classifyConnectError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var redisErr redis.Error
	if errors.As(err, &redisErr) {
		return &ReplyError{Message: err.Error()}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	return &dbx.DialError{Kind: "Redis", Err: err}
}

func newSessionID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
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

// Databases lists the Redis logical databases (db0, db1, ...). It asks the
// server for its configured database count and falls back to 16 when CONFIG is
// disabled or renamed.
func (m *Manager) Databases(ctx context.Context, id string) ([]string, error) {
	s, ok := m.get(id)
	if !ok {
		return nil, dbx.ErrSessionNotFound
	}
	count := int64(16)
	reply, err := s.root.Do(ctx, "CONFIG", "GET", "databases").Result()
	if err == nil {
		if arr, ok := reply.([]any); ok && len(arr) >= 2 {
			if n, ok := parseAnyInt(arr[1]); ok && n > 0 && n <= 256 {
				count = n
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	databases := make([]string, count)
	for i := range databases {
		databases[i] = dbx.RedisDBName(i)
	}
	return databases, nil
}

// Query executes one Redis command in the session.
func (m *Manager) Query(ctx context.Context, id string, req dbx.QueryRequest, readOnly bool) (dbx.QueryResult, error) {
	s, ok := m.get(id)
	if !ok {
		return dbx.QueryResult{}, dbx.ErrSessionNotFound
	}
	req.SQL = strings.TrimSpace(req.SQL)
	req.Database = strings.TrimSpace(req.Database)
	return s.Execute(ctx, req, readOnly, m.opts.MaxRows)
}

// Keys returns one SCAN page of keys in the selected database together with
// each key's type and TTL.
func (m *Manager) Keys(ctx context.Context, id, db string, cursor uint64, match string, count int64) (dbx.KeyPage, error) {
	s, ok := m.get(id)
	if !ok {
		return dbx.KeyPage{}, dbx.ErrSessionNotFound
	}
	dbIndex := s.defaultDB
	if strings.TrimSpace(db) != "" {
		parsed, err := dbx.ParseRedisDB(db)
		if err != nil {
			return dbx.KeyPage{}, err
		}
		dbIndex = parsed
	}
	if count <= 0 {
		count = 100
	} else if count > 500 {
		count = 500
	}
	match = strings.TrimSpace(match)
	if match == "" {
		match = "*"
	}
	if len(match) > 256 {
		return dbx.KeyPage{}, &dbx.ValidationError{Field: "match", Message: "匹配模式过长"}
	}

	client, err := s.clientFor(dbIndex)
	if err != nil {
		return dbx.KeyPage{}, &dbx.QueryError{Op: "open Redis database pool", Err: err}
	}
	keys, next, err := client.Scan(ctx, cursor, match, count).Result()
	if err != nil {
		return dbx.KeyPage{}, wrapRedisErr(ctx, "scan keys", err)
	}

	page := dbx.KeyPage{
		Keys:   make([]dbx.KeyInfo, 0, len(keys)),
		Cursor: next,
		Done:   next == 0,
	}
	if len(keys) == 0 {
		return page, nil
	}

	pipe := client.Pipeline()
	typeCmds := make([]*redis.Cmd, len(keys))
	ttlCmds := make([]*redis.Cmd, len(keys))
	for i, key := range keys {
		typeCmds[i] = pipe.Do(ctx, "TYPE", key)
		ttlCmds[i] = pipe.Do(ctx, "TTL", key)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return dbx.KeyPage{}, ctxErr
		}
		var redisErr redis.Error
		if !errors.As(err, &redisErr) {
			return dbx.KeyPage{}, &dbx.QueryError{Op: "read key metadata", Err: err}
		}
	}

	seen := make(map[string]struct{}, len(keys))
	for i, key := range keys {
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		typ, typeErr := typeCmds[i].Text()
		if typeErr != nil || typ == "" || typ == "none" {
			// The key expired between SCAN and TYPE.
			continue
		}
		ttl := int64(-2)
		if v, err := ttlCmds[i].Int64(); err == nil {
			ttl = v
		}
		page.Keys = append(page.Keys, dbx.KeyInfo{Key: key, Type: typ, TTL: ttl})
	}
	return page, nil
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

var _ dbx.KeyBackend = (*Manager)(nil)

// Session is one live Redis session. It keeps a default client plus lazily
// created per-database clients so selecting a DB never relies on connection
// state shared by pooled connections.
type Session struct {
	id            string
	cfg           dbx.ConnConfig
	defaultDB     int
	serverVersion string

	root    *redis.Client
	clients map[int]*redis.Client

	clientMu sync.Mutex
	closed   atomic.Bool
	// lastUsed is a UnixNano timestamp updated on each access.
	lastUsed atomic.Int64
}

func (s *Session) touch() {
	s.lastUsed.Store(time.Now().UnixNano())
}

// Close releases every client owned by the session.
func (s *Session) Close() {
	if !s.closed.CompareAndSwap(false, true) {
		return
	}
	s.clientMu.Lock()
	clients := make([]*redis.Client, 0, len(s.clients)+1)
	if s.root != nil {
		clients = append(clients, s.root)
	}
	for _, client := range s.clients {
		clients = append(clients, client)
	}
	s.clients = nil
	s.clientMu.Unlock()

	for _, client := range clients {
		_ = client.Close()
	}
}

// clientFor returns the client bound to db. Passing the session's default
// database reuses the default client.
func (s *Session) clientFor(db int) (*redis.Client, error) {
	if s.closed.Load() {
		return nil, redis.ErrClosed
	}
	if db == s.defaultDB {
		return s.root, nil
	}

	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if s.closed.Load() {
		return nil, redis.ErrClosed
	}
	if client, ok := s.clients[db]; ok {
		return client, nil
	}
	if len(s.clients) >= maxPoolsPerSession {
		return nil, fmt.Errorf("too many Redis databases opened in one session (max %d)", maxPoolsPerSession)
	}
	client := openClient(s.cfg, db)
	s.clients[db] = client
	return client, nil
}

// Execute runs one Redis command and returns its result. In read-only mode
// commands outside the allowlist are rejected before touching Redis.
func (s *Session) Execute(ctx context.Context, req dbx.QueryRequest, readOnly bool, maxRows int) (dbx.QueryResult, error) {
	args, err := ParseCommand(req.SQL)
	if err != nil {
		return dbx.QueryResult{}, err
	}
	if err := CheckSupportedCommand(args); err != nil {
		return dbx.QueryResult{}, err
	}
	dbIndex := s.defaultDB
	if req.Database != "" {
		parsed, err := dbx.ParseRedisDB(req.Database)
		if err != nil {
			return dbx.QueryResult{}, err
		}
		dbIndex = parsed
	}
	if readOnly && !IsReadOnlyCommand(args) {
		return dbx.QueryResult{}, dbx.ErrReadOnly
	}
	if maxRows <= 0 {
		maxRows = 1000
	}

	client, err := s.clientFor(dbIndex)
	if err != nil {
		return dbx.QueryResult{}, &dbx.QueryError{Op: "open Redis database pool", Err: err}
	}

	start := time.Now()
	raw, err := client.Do(ctx, stringArgsToAny(args)...).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			raw = nil
		} else {
			return dbx.QueryResult{}, wrapRedisErr(ctx, "execute command", err)
		}
	}

	columns, rows, truncated := formatReply(args, raw, maxRows)
	if columns == nil {
		columns = []dbx.ColumnMeta{}
	}
	if rows == nil {
		rows = [][]any{}
	}
	return dbx.QueryResult{
		Columns:       columns,
		Rows:          rows,
		RowCount:      len(rows),
		Truncated:     truncated,
		DurationMs:    elapsedMs(start),
		StatementType: dbx.StatementQuery,
		Database:      dbx.RedisDBName(dbIndex),
	}, nil
}

func wrapRedisErr(ctx context.Context, op string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	var redisErr redis.Error
	if errors.As(err, &redisErr) {
		return &ReplyError{Message: err.Error()}
	}
	return &dbx.QueryError{Op: op, Err: err}
}

func stringArgsToAny(args []string) []any {
	out := make([]any, len(args))
	for i, arg := range args {
		out[i] = arg
	}
	return out
}

func elapsedMs(start time.Time) float64 {
	return float64(time.Since(start).Nanoseconds()) / 1e6
}

func parseAnyInt(v any) (int64, bool) {
	switch x := v.(type) {
	case int64:
		return x, true
	case int:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n, err == nil
	case []byte:
		n, err := strconv.ParseInt(strings.TrimSpace(string(x)), 10, 64)
		return n, err == nil
	default:
		return 0, false
	}
}
