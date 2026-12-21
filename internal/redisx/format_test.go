package redisx

import (
	"reflect"
	"testing"

	"sqlclient/internal/dbx"
)

func colNames(cols []dbx.ColumnMeta) []string {
	names := make([]string, len(cols))
	for i, col := range cols {
		names[i] = col.Name
	}
	return names
}

func assertRows(t *testing.T, got [][]any, want [][]any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %#v, want %#v", got, want)
	}
}

func TestFormatScalarReplies(t *testing.T) {
	cols, rows, truncated := formatReply([]string{"GET", "k"}, nil, 10)
	if cols[0].Name != "value" || cols[0].Type != "nil" || truncated {
		t.Fatalf("nil reply: cols=%+v truncated=%v", cols, truncated)
	}
	assertRows(t, rows, [][]any{{nil}})

	cols, rows, _ = formatReply([]string{"GET", "k"}, "hello", 10)
	if cols[0].Type != "string" {
		t.Fatalf("string reply type = %q", cols[0].Type)
	}
	assertRows(t, rows, [][]any{{"hello"}})

	cols, rows, _ = formatReply([]string{"DBSIZE"}, int64(42), 10)
	if cols[0].Type != "integer" {
		t.Fatalf("integer reply type = %q", cols[0].Type)
	}
	assertRows(t, rows, [][]any{{"42"}})

	cols, rows, _ = formatReply([]string{"MGET", "a", "b"}, []any{"x", nil, int64(3)}, 10)
	if cols[0].Name != "value" || cols[0].Type != "mixed" {
		t.Fatalf("flat array cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"x"}, {nil}, {"3"}})

	cols, rows, _ = formatReply([]string{"SMEMBERS", "empty"}, []any{}, 10)
	if len(cols) != 1 || len(rows) != 0 {
		t.Fatalf("empty array cols=%+v rows=%#v", cols, rows)
	}

	// flat arrays are truncated to maxRows
	_, rows, truncated = formatReply([]string{"LRANGE", "l", "0", "-1"}, []any{"a", "b", "c", "d"}, 2)
	if !truncated || len(rows) != 2 {
		t.Fatalf("truncated=%v rows=%#v", truncated, rows)
	}
}

func TestFormatHGetAllAndWithScores(t *testing.T) {
	cols, rows, truncated := formatReply([]string{"HGETALL", "h"}, []any{"f1", "v1", "f2", "v2"}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"field", "value"}) || truncated {
		t.Fatalf("HGETALL cols=%+v truncated=%v", cols, truncated)
	}
	assertRows(t, rows, [][]any{{"f1", "v1"}, {"f2", "v2"}})

	_, rows, truncated = formatReply([]string{"HGETALL", "h"}, []any{"f1", "v1", "f2", "v2"}, 1)
	if !truncated || len(rows) != 1 {
		t.Fatalf("HGETALL truncation = %v, %#v", truncated, rows)
	}

	cols, rows, _ = formatReply([]string{"ZRANGE", "z", "0", "-1", "WITHSCORES"}, []any{"a", "1.5", "b", "2"}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"member", "score"}) {
		t.Fatalf("ZRANGE WITHSCORES cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"a", "1.5"}, {"b", "2"}})

	// without WITHSCORES it is a plain flat array
	cols, rows, _ = formatReply([]string{"ZRANGE", "z", "0", "-1"}, []any{"a", "b"}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"value"}) {
		t.Fatalf("ZRANGE cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"a"}, {"b"}})
}

func TestFormatScanReplies(t *testing.T) {
	cols, rows, truncated := formatReply([]string{"SCAN", "0"}, []any{"42", []any{"a", "b"}}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"cursor", "value"}) || truncated {
		t.Fatalf("SCAN cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"42", "a"}, {"42", "b"}})

	_, rows, _ = formatReply([]string{"SCAN", "0"}, []any{"0", []any{}}, 10)
	assertRows(t, rows, [][]any{{"0", nil}})

	cols, rows, _ = formatReply([]string{"HSCAN", "h", "0"}, []any{"7", []any{"f", "v"}}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"cursor", "field", "value"}) {
		t.Fatalf("HSCAN cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"7", "f", "v"}})

	cols, rows, _ = formatReply([]string{"ZSCAN", "z", "0"}, []any{"0", []any{"m", "2.5", "n", "3"}}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"cursor", "member", "score"}) {
		t.Fatalf("ZSCAN cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"0", "m", "2.5"}, {"0", "n", "3"}})
}

func TestFormatInfoAndStream(t *testing.T) {
	info := "# Server\r\nredis_version:7.2.0\r\nos:Linux\r\n# Clients\r\nconnected_clients:1\r\n"
	cols, rows, truncated := formatReply([]string{"INFO"}, info, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"section", "field", "value"}) || truncated {
		t.Fatalf("INFO cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{
		{"Server", "redis_version", "7.2.0"},
		{"Server", "os", "Linux"},
		{"Clients", "connected_clients", "1"},
	})

	_, rows, truncated = formatReply([]string{"INFO"}, info, 2)
	if !truncated || len(rows) != 2 {
		t.Fatalf("INFO truncation = %v, %#v", truncated, rows)
	}

	reply := []any{
		[]any{"1-0", []any{"field", "value", "field2", "value2"}},
		[]any{"2-0", []any{"field", "other"}},
	}
	cols, rows, _ = formatReply([]string{"XRANGE", "s", "-", "+"}, reply, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"id", "field", "value"}) {
		t.Fatalf("XRANGE cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{
		{"1-0", "field", "value"},
		{"1-0", "field2", "value2"},
		{"2-0", "field", "other"},
	})
}

func TestFormatNestedAndMapReplies(t *testing.T) {
	cols, rows, _ := formatReply([]string{"CUSTOM"}, []any{[]any{"a", "b"}, []any{"c", "d"}}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"field", "value"}) {
		t.Fatalf("pair array cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"a", "b"}, {"c", "d"}})

	cols, rows, _ = formatReply([]string{"CUSTOM"}, []any{[]any{"a", "b", "c"}}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"col1", "col2", "col3"}) {
		t.Fatalf("triple array cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"a", "b", "c"}})

	cols, rows, _ = formatReply([]string{"CUSTOM"}, map[string]any{"b": "2", "a": "1"}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"field", "value"}) {
		t.Fatalf("map cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"a", "1"}, {"b", "2"}})

	// Mixed nested reply becomes compact JSON in one value column
	cols, rows, _ = formatReply([]string{"CUSTOM"}, []any{"scalar", []any{"nested", int64(2)}}, 10)
	if !reflect.DeepEqual(colNames(cols), []string{"value"}) {
		t.Fatalf("mixed cols=%+v", cols)
	}
	assertRows(t, rows, [][]any{{"scalar"}, {`["nested",2]`}})
}
