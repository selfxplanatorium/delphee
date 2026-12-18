package parse

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// M is the JSON-like shape returned by every parser in this package.
type M = map[string]any

var (
	wsRun    = regexp.MustCompile(`[\t\n\v\f\r \x{00a0}]+`)
	trailing = regexp.MustCompile(`:$`)
	tagRun   = regexp.MustCompile(`<[^>]+>`)
	brTag    = regexp.MustCompile(`(?i)<br\s*/?>`)
	dateItRe = regexp.MustCompile(`(\d{1,2})/(\d{1,2})/(\d{4})`)
	numRe    = regexp.MustCompile(`[^\d.,-]`)
	intRe    = regexp.MustCompile(`-?\d+`)

	headerStudentRe = regexp.MustCompile(`(?is)Studente:\s*(.*?)\s*(?:Matricola:|Corso|$)`)
	headerMatrRe    = regexp.MustCompile(`(?i)Matricola:\s*(\d+)`)
	headerCdlRe     = regexp.MustCompile(`(?is)Corso di Laurea:\s*(.+?)\s*$`)
)

// Load parses a Delphi HTML page into a goquery document.
func Load(html string) *goquery.Document {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		// NewDocumentFromReader only fails on reader errors; strings.Reader
		// never fails.
		panic(err)
	}
	return doc
}

// Clean collapses whitespace (including nbsp), trims, and strips a trailing colon.
func Clean(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\u00a0", " ")
	s = wsRun.ReplaceAllString(s, " ")
	s = trailing.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

// Empty reports whether s is one of Delphi's empty markers.
func Empty(s string) bool {
	t := strings.TrimSpace(s)
	return t == "" || t == "---" || t == "--" || t == "-"
}

// Null returns a cleaned string, or nil for empty markers.
func Null(s string) any {
	t := Clean(s)
	if Empty(t) {
		return nil
	}
	return t
}

// Date converts "DD/MM/YYYY" (anywhere in s) to ISO "YYYY-MM-DD", else nil.
func Date(s string) any {
	m := dateItRe.FindStringSubmatch(Clean(s))
	if m == nil {
		return nil
	}
	d, _ := strconv.Atoi(m[1])
	mo, _ := strconv.Atoi(m[2])
	y, _ := strconv.Atoi(m[3])
	return pad4(y) + "-" + pad2(mo) + "-" + pad2(d)
}

func pad2(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

func pad4(n int) string {
	s := strconv.Itoa(n)
	for len(s) < 4 {
		s = "0" + s
	}
	return s
}

// Float parses the first decimal number in s, using a comma as decimal point.
func Float(s string) any {
	t := Clean(s)
	if Empty(t) {
		return nil
	}
	cleaned := numRe.ReplaceAllString(t, "")
	cleaned = strings.Replace(cleaned, ",", ".", 1)
	if cleaned == "" || cleaned == "-" {
		return nil
	}
	n, err := strconv.ParseFloat(cleaned, 64)
	if err != nil || math.IsInf(n, 0) || math.IsNaN(n) {
		return nil
	}
	return n
}

// Int parses the first integer in s.
func Int(s string) any {
	m := intRe.FindString(Clean(s))
	if m == "" {
		return nil
	}
	n, err := strconv.Atoi(m)
	if err != nil {
		return nil
	}
	return n
}

// Breaks extracts text from a selection, treating <br> and tags as spaces.
func Breaks(sel *goquery.Selection) string {
	html, _ := sel.Html()
	html = brTag.ReplaceAllString(html, " ")
	html = tagRun.ReplaceAllString(html, " ")
	return Clean(html)
}

// Header parses the shared td.riepilogo header block.
func Header(doc *goquery.Document) M {
	text := Clean(doc.Find("td.riepilogo").First().Text())
	var studente any
	if m := headerStudentRe.FindStringSubmatch(text); m != nil {
		studente = strings.TrimSpace(m[1])
	}
	var matricola any
	if m := headerMatrRe.FindStringSubmatch(text); m != nil {
		matricola = m[1]
	}
	var cdl any
	if m := headerCdlRe.FindStringSubmatch(text); m != nil {
		cdl = strings.TrimSpace(m[1])
	}
	return M{
		"studente":  studente,
		"matricola": matricola,
		"cdl":       cdl,
	}
}

// nonEmpty maps the empty string to nil, matching TS `s || null`.
func nonEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// mapValueString extracts a string from a nullable map value.
func mapValueString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
