package redisx

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"sqlclient/internal/dbx"
)

// formatReply turns a raw Redis reply into the shared tabular result shape.
// Common commands get a dedicated shape (INFO, HGETALL, *SCAN, *RANGE
// WITHSCORES, XRANGE); everything else falls back to a generic layout.
func formatReply(args []string, reply any, maxRows int) ([]dbx.ColumnMeta, [][]any, bool) {
	if maxRows <= 0 {
		maxRows = 1000
	}
	cmd := CommandName(args)
	switch cmd {
	case "INFO":
		if text, ok := reply.(string); ok {
			return formatInfo(text, maxRows)
		}
	case "HGETALL":
		if arr, ok := reply.([]any); ok {
			return formatFlatPairs(arr, "field", "value", maxRows)
		}
	case "ZRANGE", "ZREVRANGE", "ZRANGEBYSCORE", "ZREVRANGEBYSCORE", "ZRANGEBYLEX", "ZREVRANGEBYLEX":
		if hasFlag(args[1:], "WITHSCORES") {
			if arr, ok := reply.([]any); ok {
				return formatFlatPairs(arr, "member", "score", maxRows)
			}
		}
	case "SCAN", "HSCAN", "SSCAN", "ZSCAN":
		if cols, rows, truncated, ok := formatScanReply(cmd, reply, maxRows); ok {
			return cols, rows, truncated
		}
	case "XRANGE", "XREVRANGE":
		if arr, ok := reply.([]any); ok {
			return formatStreamEntries(arr, maxRows)
		}
	}
	return formatGeneric(reply, maxRows)
}

func makeColumns(names []string, typ string) []dbx.ColumnMeta {
	cols := make([]dbx.ColumnMeta, len(names))
	for i, name := range names {
		cols[i] = dbx.ColumnMeta{Name: name, Type: typ}
	}
	return cols
}

func formatInfo(text string, maxRows int) ([]dbx.ColumnMeta, [][]any, bool) {
	cols := makeColumns([]string{"section", "field", "value"}, "string")
	rows := make([][]any, 0, 64)
	truncated := false
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "#") {
			section = strings.TrimSpace(strings.TrimPrefix(line, "#"))
			continue
		}
		field, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		if len(rows) >= maxRows {
			truncated = true
			break
		}
		rows = append(rows, []any{section, field, value})
	}
	return cols, rows, truncated
}

// formatFlatPairs handles commands whose RESP2 reply is a flat alternating
// list (HGETALL, ZRANGE ... WITHSCORES).
func formatFlatPairs(arr []any, firstName, secondName string, maxRows int) ([]dbx.ColumnMeta, [][]any, bool) {
	cols := makeColumns([]string{firstName, secondName}, "string")
	total := (len(arr) + 1) / 2
	limit := total
	truncated := false
	if limit > maxRows {
		limit = maxRows
		truncated = true
	}
	rows := make([][]any, 0, limit)
	for i := 0; i < limit; i++ {
		left := valueToCell(arr[2*i])
		var right any
		if 2*i+1 < len(arr) {
			right = valueToCell(arr[2*i+1])
		}
		rows = append(rows, []any{left, right})
	}
	return cols, rows, truncated
}

// formatScanReply formats SCAN/HSCAN/SSCAN/ZSCAN replies shaped as
// [cursor, [items...]].
func formatScanReply(cmd string, reply any, maxRows int) ([]dbx.ColumnMeta, [][]any, bool, bool) {
	arr, ok := reply.([]any)
	if !ok || len(arr) < 2 {
		return nil, nil, false, false
	}
	items, ok := arr[1].([]any)
	if !ok {
		return nil, nil, false, false
	}
	cursor := valueToCell(arr[0])

	switch cmd {
	case "ZSCAN":
		cols := makeColumns([]string{"cursor", "member", "score"}, "string")
		rows, truncated := scanPairs(cursor, items, 2, maxRows, 3)
		return cols, rows, truncated, true
	case "HSCAN":
		cols := makeColumns([]string{"cursor", "field", "value"}, "string")
		rows, truncated := scanPairs(cursor, items, 2, maxRows, 3)
		return cols, rows, truncated, true
	default: // SCAN, SSCAN
		cols := makeColumns([]string{"cursor", "value"}, "string")
		rows, truncated := scanPairs(cursor, items, 1, maxRows, 2)
		return cols, rows, truncated, true
	}
}

// scanPairs groups items into rows of pairSize values prefixed by the cursor.
// When there are no items a single row with the cursor and NULLs is returned
// so the next cursor stays visible.
func scanPairs(cursor any, items []any, pairSize, maxRows, width int) ([][]any, bool) {
	if len(items) == 0 {
		row := make([]any, width)
		row[0] = cursor
		return [][]any{row}, false
	}
	groups := (len(items) + pairSize - 1) / pairSize
	limit := groups
	truncated := false
	if limit > maxRows {
		limit = maxRows
		truncated = true
	}
	rows := make([][]any, 0, limit)
	for g := 0; g < limit; g++ {
		row := make([]any, width)
		row[0] = cursor
		for j := 0; j < pairSize; j++ {
			idx := g*pairSize + j
			if idx < len(items) {
				row[1+j] = valueToCell(items[idx])
			}
		}
		rows = append(rows, row)
	}
	return rows, truncated
}

func formatStreamEntries(entries []any, maxRows int) ([]dbx.ColumnMeta, [][]any, bool) {
	cols := makeColumns([]string{"id", "field", "value"}, "string")
	rows := make([][]any, 0, len(entries))
	truncated := false
entries:
	for _, entry := range entries {
		ea, ok := entry.([]any)
		if !ok || len(ea) < 2 {
			continue
		}
		id := valueToCell(ea[0])
		fields, ok := ea[1].([]any)
		if !ok || len(fields) == 0 {
			if len(rows) >= maxRows {
				truncated = true
				break
			}
			rows = append(rows, []any{id, nil, nil})
			continue
		}
		for j := 0; j+1 < len(fields); j += 2 {
			if len(rows) >= maxRows {
				truncated = true
				break entries
			}
			rows = append(rows, []any{id, valueToCell(fields[j]), valueToCell(fields[j+1])})
		}
	}
	return cols, rows, truncated
}

func formatGeneric(reply any, maxRows int) ([]dbx.ColumnMeta, [][]any, bool) {
	switch v := reply.(type) {
	case nil:
		return []dbx.ColumnMeta{{Name: "value", Type: "nil"}}, [][]any{{nil}}, false
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		rows := make([][]any, 0, len(keys))
		truncated := false
		for _, k := range keys {
			if len(rows) >= maxRows {
				truncated = true
				break
			}
			rows = append(rows, []any{k, valueToCell(v[k])})
		}
		return makeColumns([]string{"field", "value"}, "string"), rows, truncated
	case []any:
		return formatArray(v, maxRows)
	default:
		return []dbx.ColumnMeta{{Name: "value", Type: scalarType(reply)}}, [][]any{{valueToCell(reply)}}, false
	}
}

func formatArray(arr []any, maxRows int) ([]dbx.ColumnMeta, [][]any, bool) {
	if len(arr) == 0 {
		return []dbx.ColumnMeta{{Name: "value", Type: "array"}}, [][]any{}, false
	}
	if allScalars(arr) {
		limit := len(arr)
		truncated := false
		if limit > maxRows {
			limit = maxRows
			truncated = true
		}
		rows := make([][]any, 0, limit)
		for _, item := range arr[:limit] {
			rows = append(rows, []any{valueToCell(item)})
		}
		return []dbx.ColumnMeta{{Name: "value", Type: commonScalarType(arr)}}, rows, truncated
	}
	if allScalarArrays(arr) {
		width := 0
		for _, item := range arr {
			inner, _ := item.([]any)
			if len(inner) > width {
				width = len(inner)
			}
		}
		names := make([]string, width)
		switch width {
		case 1:
			names[0] = "value"
		case 2:
			names[0] = "field"
			names[1] = "value"
		default:
			for i := range names {
				names[i] = "col" + strconv.Itoa(i+1)
			}
		}
		limit := len(arr)
		truncated := false
		if limit > maxRows {
			limit = maxRows
			truncated = true
		}
		rows := make([][]any, 0, limit)
		for _, item := range arr[:limit] {
			inner, _ := item.([]any)
			row := make([]any, width)
			for i := 0; i < width && i < len(inner); i++ {
				row[i] = valueToCell(inner[i])
			}
			rows = append(rows, row)
		}
		return makeColumns(names, "string"), rows, truncated
	}

	// Mixed or deeply nested replies are shown as compact JSON per element.
	limit := len(arr)
	truncated := false
	if limit > maxRows {
		limit = maxRows
		truncated = true
	}
	rows := make([][]any, 0, limit)
	for _, item := range arr[:limit] {
		if isScalar(item) {
			rows = append(rows, []any{valueToCell(item)})
		} else {
			rows = append(rows, []any{compactValue(item)})
		}
	}
	return makeColumns([]string{"value"}, "json"), rows, truncated
}

func hasFlag(args []string, flag string) bool {
	for _, arg := range args {
		if strings.EqualFold(arg, flag) {
			return true
		}
	}
	return false
}

func allScalars(arr []any) bool {
	for _, item := range arr {
		if !isScalar(item) {
			return false
		}
	}
	return true
}

func allScalarArrays(arr []any) bool {
	for _, item := range arr {
		inner, ok := item.([]any)
		if !ok || !allScalars(inner) {
			return false
		}
	}
	return true
}

func isScalar(v any) bool {
	switch v.(type) {
	case nil, string, []byte, int, int64, uint64, float64, bool, time.Time:
		return true
	default:
		return false
	}
}

func scalarType(v any) string {
	switch v.(type) {
	case nil:
		return "nil"
	case string, []byte:
		return "string"
	case int, int64, uint64:
		return "integer"
	case float64:
		return "double"
	case bool:
		return "boolean"
	case time.Time:
		return "time"
	default:
		return "any"
	}
}

func commonScalarType(arr []any) string {
	kind := ""
	for _, item := range arr {
		if item == nil {
			continue
		}
		t := scalarType(item)
		if kind == "" {
			kind = t
		} else if kind != t {
			return "mixed"
		}
	}
	if kind == "" {
		return "nil"
	}
	return kind
}

// valueToCell converts one Redis reply value to a JSON-friendly cell. All
// scalars become strings so large integers keep their exact digits.
func valueToCell(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return x
	case []byte:
		return string(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case int:
		return strconv.Itoa(x)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.Format("2006-01-02 15:04:05.999999999")
	case []any, map[string]any:
		return compactValue(x)
	default:
		return fmt.Sprint(x)
	}
}

func normalizeJSON(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case []byte:
		return string(x)
	case int64:
		return x
	case int:
		return int64(x)
	case uint64:
		return x
	case float64, bool, string:
		return x
	case []any:
		out := make([]any, len(x))
		for i := range x {
			out[i] = normalizeJSON(x[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeJSON(val)
		}
		return out
	default:
		return fmt.Sprint(x)
	}
}

func compactValue(v any) string {
	raw, err := json.Marshal(normalizeJSON(v))
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}
