package insights

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// M is the JSON-like object shape used by the Go port: keys are JSON field
// names, arrays of objects are []M, nullable fields are nil, and numeric
// inputs may be int or float64 (along with the other Go integer/float types).
type M = map[string]any

const dayMillis = int64(86_400_000)

func raw(m M, key string) any {
	if m == nil {
		return nil
	}
	return m[key]
}

func asMap(v any) M {
	if v == nil {
		return nil
	}
	if x, ok := v.(map[string]any); ok {
		return x
	}
	return nil
}

func mapField(m M, key string) M {
	return asMap(raw(m, key))
}

func mapFieldPresent(m M, key string) M {
	v := raw(m, key)
	if v == nil {
		return nil
	}
	return asMap(v)
}

func asSlice(v any) []M {
	if v == nil {
		return nil
	}
	switch x := v.(type) {
	case []M:
		return x
	case []any:
		out := make([]M, 0, len(x))
		for _, item := range x {
			if item == nil {
				continue
			}
			if mm := asMap(item); mm != nil {
				out = append(out, mm)
			}
		}
		return out
	}
	return nil
}

func sliceField(m M, key string) []M {
	return asSlice(raw(m, key))
}

func getStr(m M, key string) string {
	v := raw(m, key)
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}

func getOptStr(m M, key string) (string, bool) {
	v := raw(m, key)
	if v == nil {
		return "", false
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	return fmt.Sprint(v), true
}

func getStrOr(m M, key, fallback string) string {
	if s, ok := getOptStr(m, key); ok {
		return s
	}
	return fallback
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case nil:
		return 0, false
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int8:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	case uint:
		return float64(x), true
	case uint8:
		return float64(x), true
	case uint16:
		return float64(x), true
	case uint32:
		return float64(x), true
	case uint64:
		return float64(x), true
	case jsonNumber:
		f, err := strconv.ParseFloat(string(x), 64)
		return f, err == nil
	}
	return 0, false
}

// jsonNumber lets callers pass json.Number-like string values without importing
// encoding/json in every file. It is only a compatibility hook for tests/tools.
type jsonNumber string

func getNum(m M, key string) (float64, bool) {
	return toFloat(raw(m, key))
}

func getNumOr(m M, key string, fallback float64) float64 {
	if v, ok := getNum(m, key); ok {
		return v
	}
	return fallback
}

func getBool(m M, key string) bool {
	v := raw(m, key)
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func getBoolOpt(m M, key string) (bool, bool) {
	v := raw(m, key)
	if v == nil {
		return false, false
	}
	if b, ok := v.(bool); ok {
		return b, true
	}
	return false, false
}

func jsNumberString(n float64) string {
	if math.IsNaN(n) {
		return "NaN"
	}
	if math.IsInf(n, 1) {
		return "Infinity"
	}
	if math.IsInf(n, -1) {
		return "-Infinity"
	}
	if n == 0 {
		return "0"
	}
	if math.Trunc(n) == n && math.Abs(n) < 1e21 {
		return strconv.FormatFloat(n, 'f', 0, 64)
	}
	return strconv.FormatFloat(n, 'g', -1, 64)
}

func jsNumber(v any) float64 {
	if v == nil {
		return 0
	}
	if f, ok := toFloat(v); ok {
		return f
	}
	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if s == "" {
			return 0
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
		return math.NaN()
	}
	return math.NaN()
}

func jsTemplate(v any) string {
	if v == nil {
		return "null"
	}
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "true"
		}
		return "false"
	}
	if f, ok := toFloat(v); ok {
		return jsNumberString(f)
	}
	return fmt.Sprint(v)
}

func round(n float64, digits int) float64 {
	f := math.Pow10(digits)
	return math.Floor(n*f+0.5) / f
}

var cleanNameRe = regexp.MustCompile(`(?i)\s*\((UNICO|[A-Z]-[A-Z]|CANALE [^)]*)\)\s*$`)

func cleanName(n string) string {
	return strings.TrimSpace(cleanNameRe.ReplaceAllString(n, ""))
}

func cmpLocale(a, b string) int {
	la, lb := strings.ToLower(a), strings.ToLower(b)
	if la < lb {
		return -1
	}
	if la > lb {
		return 1
	}
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func parseDateMillis(iso string) int64 {
	for _, layout := range []string{"2006-01-02", time.RFC3339, time.RFC3339Nano} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t.UTC().UnixMilli()
		}
	}
	// JS Date.parse also accepts a date-time without a zone in some contexts;
	// accept the common ISO form as UTC as well.
	if t, err := time.Parse("2006-01-02T15:04:05", iso); err == nil {
		return t.UTC().UnixMilli()
	}
	return 0
}

func addDays(iso string, days int) string {
	ms := parseDateMillis(iso) + int64(days)*dayMillis
	return time.UnixMilli(ms).UTC().Format("2006-01-02")
}

func daysBetween(a, b string) int {
	diff := parseDateMillis(a) - parseDateMillis(b)
	if diff < 0 {
		diff = -diff
	}
	return int(math.Round(float64(diff) / float64(dayMillis)))
}

func aaOf(iso string) string {
	if len(iso) < 7 {
		return ""
	}
	y, _ := strconv.Atoi(iso[0:4])
	m, _ := strconv.Atoi(iso[5:7])
	if m >= 11 {
		return fmt.Sprintf("%d/%d", y, y+1)
	}
	return fmt.Sprintf("%d/%d", y-1, y)
}

// AAOf is the academic-year helper exported by the TypeScript module.
func AAOf(iso string) string { return aaOf(iso) }

func fixed2(n float64) string {
	return strconv.FormatFloat(n, 'f', 2, 64)
}
