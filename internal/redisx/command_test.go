package redisx

import (
	"errors"
	"reflect"
	"testing"

	"sqlclient/internal/dbx"
)

func TestParseCommand(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{name: "simple", input: "GET foo", want: []string{"GET", "foo"}},
		{name: "spaces and case", input: "  hgetall   user:1  ", want: []string{"hgetall", "user:1"}},
		{name: "double quotes", input: `SET "my key" "hello world"`, want: []string{"SET", "my key", "hello world"}},
		{name: "single quotes", input: `SET 'a b' 'c d'`, want: []string{"SET", "a b", "c d"}},
		{name: "empty quoted arg", input: `SET k ""`, want: []string{"SET", "k", ""}},
		{name: "escapes", input: `SET "a\"b" "line\nnext\tend"`, want: []string{"SET", `a"b`, "line\nnext\tend"}},
		{name: "hex escape", input: `SET "\x41\x42" v`, want: []string{"SET", "AB", "v"}},
		{name: "concatenated quotes", input: `SET foo"bar" baz`, want: []string{"SET", "foobar", "baz"}},
		{name: "backslash outside quotes", input: `GET a\ b`, want: []string{"GET", "a b"}},
		{name: "unclosed quote", input: `SET "a b`, wantErr: true},
		{name: "newline rejected", input: "GET a\nSET b c", wantErr: true},
		{name: "cr rejected", input: "GET a\rSET b c", wantErr: true},
		{name: "blank", input: "  \t ", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseCommand(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseCommand(%q) = %v, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseCommand(%q): %v", tc.input, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseCommand(%q) = %#v, want %#v", tc.input, got, tc.want)
			}
		})
	}

	if _, err := ParseCommand("  "); !errors.Is(err, dbx.ErrEmptySQL) {
		t.Fatalf("blank command error = %v, want ErrEmptySQL", err)
	}
	var verr *dbx.ValidationError
	if _, err := ParseCommand(`GET "unclosed`); !errors.As(err, &verr) {
		t.Fatalf("unclosed quote error = %v, want *ValidationError", err)
	}
}

func TestIsReadOnlyCommand(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"GET key", true},
		{"get key", true},
		{"MGET a b", true},
		{"HGETALL user:1", true},
		{"LRANGE list 0 -1", true},
		{"SMEMBERS set", true},
		{"ZRANGE z 0 -1 WITHSCORES", true},
		{"SCAN 0 MATCH a*", true},
		{"INFO server", true},
		{"TYPE key", true},
		{"TTL key", true},
		{"XINFO STREAM s", true},
		{"CONFIG GET databases", true},
		{"CLIENT LIST", true},
		{"SLOWLOG GET 10", true},
		{"ACL WHOAMI", true},
		{"OBJECT ENCODING key", true},
		{"MEMORY USAGE key", true},
		{"PUBSUB CHANNELS", true},
		{"SET key value", false},
		{"DEL key", false},
		{"HSET h f v", false},
		{"EXPIRE key 10", false},
		{"CONFIG SET maxmemory 1", false},
		{"CLIENT KILL ID 1", false},
		{"SLOWLOG RESET", false},
		{"EVAL return 1 0", false},
		{"FLUSHALL", false},
		{"MULTI", false},
		{"CONFIG", false},
		{"", false},
	}
	for _, tc := range cases {
		args, err := ParseCommand(tc.input)
		if tc.input == "" {
			args = nil
		} else if err != nil {
			t.Fatalf("ParseCommand(%q): %v", tc.input, err)
		}
		if got := IsReadOnlyCommand(args); got != tc.want {
			t.Errorf("IsReadOnlyCommand(%q) = %v, want %v", tc.input, got, tc.want)
		}
	}
}

func TestCheckSupportedCommand(t *testing.T) {
	blocked := []string{"SELECT 1", "SUBSCRIBE ch", "PSUBSCRIBE ch*", "MONITOR", "AUTH pw", "HELLO 3", "QUIT", "RESET"}
	for _, input := range blocked {
		args, err := ParseCommand(input)
		if err != nil {
			t.Fatalf("ParseCommand(%q): %v", input, err)
		}
		var verr *dbx.ValidationError
		if err := CheckSupportedCommand(args); !errors.As(err, &verr) {
			t.Errorf("CheckSupportedCommand(%q) = %v, want *ValidationError", input, err)
		}
	}
	for _, input := range []string{"GET key", "SET key value", "SCAN 0", "MULTI", "CONFIG GET databases"} {
		args, _ := ParseCommand(input)
		if err := CheckSupportedCommand(args); err != nil {
			t.Errorf("CheckSupportedCommand(%q) unexpected error: %v", input, err)
		}
	}
}
