package mysqlx

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func TestNewManagerDefaults(t *testing.T) {
	m := NewManager(ManagerOptions{})
	if m.opts.MaxSessions <= 0 || m.opts.SessionIdle <= 0 || m.opts.MaxRows <= 0 {
		t.Fatalf("expected positive defaults, got %+v", m.opts)
	}
	if m.sessions == nil {
		t.Fatal("sessions map must be initialized")
	}
	if m.now == nil {
		t.Fatal("now func must be initialized")
	}
}

func TestManagerMissingSession(t *testing.T) {
	m := NewManager(ManagerOptions{})
	ctx := context.Background()

	if m.Disconnect("nope") {
		t.Fatal("Disconnect on missing session returned true")
	}
	if _, err := m.Databases(ctx, "nope"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("Databases error = %v, want ErrSessionNotFound", err)
	}
	if _, err := m.Tables(ctx, "nope", "db"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("Tables error = %v, want ErrSessionNotFound", err)
	}
	if _, err := m.Columns(ctx, "nope", "db", "t"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("Columns error = %v, want ErrSessionNotFound", err)
	}
	if _, err := m.Routines(ctx, "nope", "db"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("Routines error = %v, want ErrSessionNotFound", err)
	}
	if _, err := m.Query(ctx, "nope", QueryRequest{SQL: "SELECT 1"}, false); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("Query error = %v, want ErrSessionNotFound", err)
	}
}

func TestManagerConnectValidation(t *testing.T) {
	m := NewManager(ManagerOptions{})
	_, err := m.Connect(context.Background(), ConnConfig{User: ""})
	var verr *ValidationError
	if !errors.As(err, &verr) {
		t.Fatalf("Connect error = %v, want *ValidationError", err)
	}
	if m.sessionCount() != 0 {
		t.Fatal("invalid connect must not create a session")
	}
}

func TestManagerCloseIdle(t *testing.T) {
	m := NewManager(ManagerOptions{SessionIdle: time.Minute})
	now := time.Now()

	oldSession := &Session{id: "old", pools: map[string]*sql.DB{}}
	oldSession.lastUsed.Store(now.Add(-2 * time.Minute).UnixNano())
	freshSession := &Session{id: "fresh", pools: map[string]*sql.DB{}}
	freshSession.lastUsed.Store(now.Add(-10 * time.Second).UnixNano())
	m.sessions["old"] = oldSession
	m.sessions["fresh"] = freshSession

	closed := m.closeIdle(now)
	if closed != 1 {
		t.Fatalf("closed = %d, want 1", closed)
	}
	if !oldSession.closed.Load() {
		t.Fatal("old session must be closed")
	}
	if freshSession.closed.Load() {
		t.Fatal("fresh session must stay open")
	}
	if m.sessionCount() != 1 {
		t.Fatalf("session count = %d, want 1", m.sessionCount())
	}
	if _, ok := m.sessions["fresh"]; !ok {
		t.Fatal("fresh session removed from map")
	}
}

func TestManagerCloseAllAndDisconnect(t *testing.T) {
	m := NewManager(ManagerOptions{})
	s1 := &Session{id: "a", pools: map[string]*sql.DB{}}
	s2 := &Session{id: "b", pools: map[string]*sql.DB{}}
	m.sessions["a"] = s1
	m.sessions["b"] = s2

	if !m.Disconnect("a") {
		t.Fatal("Disconnect(existing) = false")
	}
	if !s1.closed.Load() {
		t.Fatal("disconnected session not closed")
	}
	if m.Disconnect("a") {
		t.Fatal("second Disconnect = true")
	}
	if m.sessionCount() != 1 {
		t.Fatalf("count = %d, want 1", m.sessionCount())
	}

	m.CloseAll()
	if !s2.closed.Load() {
		t.Fatal("CloseAll did not close remaining session")
	}
	if m.sessionCount() != 0 {
		t.Fatalf("count after CloseAll = %d, want 0", m.sessionCount())
	}
}

func TestRunIdleReaperStops(t *testing.T) {
	m := NewManager(ManagerOptions{SessionIdle: time.Minute})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		m.RunIdleReaper(ctx, 5*time.Millisecond)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RunIdleReaper did not stop after context cancellation")
	}
}

func TestSessionClosedRejectsPool(t *testing.T) {
	s := &Session{id: "x", pools: map[string]*sql.DB{}}
	s.Close()
	if _, err := s.poolFor(""); err == nil {
		t.Fatal("closed session must reject poolFor")
	}
}
