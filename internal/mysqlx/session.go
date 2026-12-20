package mysqlx

import (
	"database/sql"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

const maxPoolsPerSession = 16

// Session is one live MySQL session. It keeps a default pool plus lazily
// created per-database pools so that selecting a database never relies on
// session state shared by pooled connections.
type Session struct {
	id            string
	cfg           ConnConfig
	serverVersion string

	root  *sql.DB // bound to cfg.Database (may be empty)
	pools map[string]*sql.DB

	poolMu sync.Mutex
	closed atomic.Bool
	// lastUsed is a UnixNano timestamp updated on each access.
	lastUsed atomic.Int64
}

func (s *Session) touch() {
	s.lastUsed.Store(time.Now().UnixNano())
}

// Close releases every connection pool owned by the session.
func (s *Session) Close() {
	if !s.closed.CompareAndSwap(false, true) {
		return
	}
	s.poolMu.Lock()
	pools := make([]*sql.DB, 0, len(s.pools)+1)
	if s.root != nil {
		pools = append(pools, s.root)
	}
	for _, db := range s.pools {
		pools = append(pools, db)
	}
	s.pools = nil
	s.poolMu.Unlock()

	for _, db := range pools {
		_ = db.Close()
	}
}

// poolFor returns the connection pool bound to database. Passing "" or the
// session's default database reuses the default pool.
func (s *Session) poolFor(database string) (*sql.DB, error) {
	if s.closed.Load() {
		return nil, sql.ErrConnDone
	}
	if database == "" || database == s.cfg.Database {
		return s.root, nil
	}

	s.poolMu.Lock()
	defer s.poolMu.Unlock()
	if s.closed.Load() {
		return nil, sql.ErrConnDone
	}
	if db, ok := s.pools[database]; ok {
		return db, nil
	}
	if len(s.pools) >= maxPoolsPerSession {
		return nil, fmt.Errorf("too many databases opened in one session (max %d)", maxPoolsPerSession)
	}
	mysqlCfg, err := DSN(s.cfg, database)
	if err != nil {
		return nil, err
	}
	db, err := openPool(mysqlCfg)
	if err != nil {
		return nil, err
	}
	s.pools[database] = db
	return db, nil
}
