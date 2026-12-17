package mysqlx

import "testing"

func TestFirstSQLKeyword(t *testing.T) {
	cases := []struct {
		sql  string
		want string
	}{
		{"SELECT 1", "SELECT"},
		{"  \n\t select 1", "SELECT"},
		{"-- comment\nSELECT 1", "SELECT"},
		{"-- just a comment", ""},
		{"# hash comment\r\nshow databases", "SHOW"},
		{"/* block */ /* second */ insert into t values (1)", "INSERT"},
		{"/* unterminated", ""},
		{"   ", ""},
		{"(select 1) union (select 2)", "SELECT"},
		{"((WITH x AS (SELECT 1) SELECT * FROM x))", "WITH"},
		{"1 + 1", ""},
		{"```", ""},
	}
	for _, tc := range cases {
		if got := firstSQLKeyword(tc.sql); got != tc.want {
			t.Errorf("firstSQLKeyword(%q) = %q, want %q", tc.sql, got, tc.want)
		}
	}
}

func TestIsReadOnlyStatement(t *testing.T) {
	cases := []struct {
		sql  string
		want bool
	}{
		{"SELECT 1", true},
		{"  show tables", true},
		{"DESCRIBE t", true},
		{"DESC t", true},
		{"EXPLAIN SELECT 1", true},
		{"WITH x AS (SELECT 1) SELECT * FROM x", true},
		{"TABLE t", true},
		{"VALUES ROW(1)", true},
		{"-- lead\nSELECT 1", true},
		{"/* lead */ SELECT 1", true},
		{"INSERT INTO t VALUES (1)", false},
		{"UPDATE t SET a = 1", false},
		{"DELETE FROM t", false},
		{"CREATE TABLE t (id INT)", false},
		{"DROP TABLE t", false},
		{"SET @x = 1", false},
		{"", false},
		{"/* only comment */", false},
	}
	for _, tc := range cases {
		if got := IsReadOnlyStatement(tc.sql); got != tc.want {
			t.Errorf("IsReadOnlyStatement(%q) = %v, want %v", tc.sql, got, tc.want)
		}
	}
}
