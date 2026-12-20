package dbx

import "testing"

func TestSessionLimiter(t *testing.T) {
	limiter := NewSessionLimiter(2)
	if !limiter.Acquire() || !limiter.Acquire() {
		t.Fatal("first two acquires should succeed")
	}
	if limiter.Acquire() {
		t.Fatal("third acquire should fail at the limit")
	}
	if limiter.Used() != 2 {
		t.Fatalf("Used = %d, want 2", limiter.Used())
	}
	limiter.Release()
	if !limiter.Acquire() {
		t.Fatal("acquire after release should succeed")
	}
	limiter.Release()
	limiter.Release()
	limiter.Release() // extra releases are ignored
	if limiter.Used() != 0 {
		t.Fatalf("Used after extra releases = %d, want 0", limiter.Used())
	}

	defaulted := NewSessionLimiter(0)
	if defaulted.max != 20 {
		t.Fatalf("default max = %d, want 20", defaulted.max)
	}
}
