package dbx

import "sync"

// SessionLimiter enforces a shared maximum number of live sessions across
// backends (for example MySQL and Redis managers sharing -max-sessions).
type SessionLimiter struct {
	mu   sync.Mutex
	max  int
	used int
}

// NewSessionLimiter creates a limiter allowing at most max sessions. Values
// <= 0 fall back to 20.
func NewSessionLimiter(max int) *SessionLimiter {
	if max <= 0 {
		max = 20
	}
	return &SessionLimiter{max: max}
}

// Acquire reserves one session slot. It reports false when the limit is
// already reached.
func (l *SessionLimiter) Acquire() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used >= l.max {
		return false
	}
	l.used++
	return true
}

// Release frees one reserved slot. Releasing more times than acquired is a
// no-op.
func (l *SessionLimiter) Release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used > 0 {
		l.used--
	}
}

// Used returns the number of currently reserved slots.
func (l *SessionLimiter) Used() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.used
}
