package mysqlx

import (
	"testing"
	"time"
)

func TestConvertValue(t *testing.T) {
	ts := time.Date(2026, 12, 17, 9, 8, 7, 123456000, time.UTC)
	cases := []struct {
		name string
		in   any
		want any
	}{
		{name: "nil", in: nil, want: nil},
		{name: "utf8 bytes", in: []byte("中文"), want: "中文"},
		{name: "empty bytes", in: []byte{}, want: ""},
		{name: "binary bytes", in: []byte{0xff, 0x00, 0xab}, want: "0xff00ab"},
		{name: "string", in: "hello", want: "hello"},
		{name: "bigint digits", in: int64(9007199254740993), want: "9007199254740993"},
		{name: "uint64 max", in: uint64(18446744073709551615), want: "18446744073709551615"},
		{name: "int", in: 42, want: "42"},
		{name: "float64", in: 1.5, want: "1.5"},
		{name: "float32", in: float32(2.25), want: "2.25"},
		{name: "bool", in: true, want: "true"},
		{name: "time", in: ts, want: "2026-12-17 09:08:07.123456"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := convertValue(tc.in); got != tc.want {
				t.Fatalf("convertValue(%#v) = %#v, want %#v", tc.in, got, tc.want)
			}
		})
	}
}
