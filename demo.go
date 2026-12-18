package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed demo.json
var demoJSONFS embed.FS

const demoMirror = `<!doctype html><meta charset=utf-8><body style="font-family:sans-serif;padding:2rem"><h1>Demo</h1><p>L'utente demo non apre pagine reali di Delphi o GOMP.</p>`

var demoRaw map[string]any

func init() {
	b, err := demoJSONFS.ReadFile("demo.json")
	if err != nil {
		panic(fmt.Errorf("read embedded demo.json: %w", err))
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&demoRaw); err != nil {
		panic(fmt.Errorf("decode embedded demo.json: %w", err))
	}
}

func isoInDays(now time.Time, days int) string {
	return now.UTC().Add(time.Duration(days) * 24 * time.Hour).Format("2006-01-02")
}

// normaliseDemo gives callers the shape the original DemoApi exposes through
// JSON: objects as map[string]any, object arrays as []map[string]any (including
// empty arrays), string arrays as []string, and JSON null as nil. Relative
// date markers from demo.json are resolved against now.
func normaliseDemo(v any, key string, now time.Time) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normaliseDemo(val, k, now)
		}
		return out
	case []any:
		if len(x) == 0 {
			if key == "dettaglio" {
				return []string{}
			}
			return []map[string]any{}
		}
		resolved := make([]any, len(x))
		allObjects := true
		allStrings := true
		for i, item := range x {
			r := normaliseDemo(item, "", now)
			resolved[i] = r
			if _, ok := r.(map[string]any); !ok {
				allObjects = false
			}
			if _, ok := r.(string); !ok {
				allStrings = false
			}
		}
		if allObjects {
			out := make([]map[string]any, len(resolved))
			for i, r := range resolved {
				out[i] = r.(map[string]any)
			}
			return out
		}
		if allStrings {
			out := make([]string, len(resolved))
			for i, r := range resolved {
				out[i] = r.(string)
			}
			return out
		}
		return resolved
	case string:
		if strings.HasPrefix(x, "@isoInDays(") && strings.HasSuffix(x, ")") {
			raw := strings.TrimSuffix(strings.TrimPrefix(x, "@isoInDays("), ")")
			if days, err := strconv.Atoi(raw); err == nil {
				return isoInDays(now, days)
			}
		}
		return x
	default:
		return v
	}
}

func demoValue(key string, now time.Time) any {
	return normaliseDemo(demoRaw[key], key, now)
}

// demoData returns the canned DemoApi response for a JSON data route. Routes
// derived from several datasets (insights, filtered esami, dossier, session
// planner and its ICS/calendar exports) are assembled by the caller.
func demoData(path string, q url.Values, now time.Time) (any, error) {
	switch path {
	case "/carriera":
		return demoValue("carriera", now), nil
	case "/anagrafica":
		return demoValue("anagrafica", now), nil
	case "/tasse":
		return demoValue("tasse", now), nil
	case "/servizi":
		return demoValue("servizi", now), nil
	case "/servizi/dettaglio":
		return map[string]any{
			"codes":  []map[string]any{},
			"azione": nil,
		}, nil
	case "/servizi/genera":
		return map[string]any{"code": "DEMO-A1B2C3"}, nil
	case "/certificati":
		return demoValue("certificati", now), nil
	case "/verbali":
		return demoValue("verbali", now), nil
	case "/esami-pendenti":
		return demoValue("pendenti", now), nil
	case "/piano":
		return demoValue("piano", now), nil
	case "/appelli":
		if strings.TrimSpace(q.Get("insegnamento")) != "" {
			return demoValue("appelli", now), nil
		}
		return demoValue("calendario", now), nil
	case "/appelli/info":
		return demoValue("infoInsegnamento", now), nil
	case "/prenotazioni":
		return demoValue("prenotazioni", now), nil
	case "/prenotazioni/dettaglio":
		return demoValue("prenotazioneDettaglio", now), nil
	case "/tasse/isee":
		return demoValue("isee", now), nil
	case "/corsi":
		return demoValue("corsi", now), nil
	default:
		return nil, fmt.Errorf("unknown demo data route %q", path)
	}
}

func demoPdfBytes(text string) []byte {
	objs := []string{
		"<</Type/Catalog/Pages 2 0 R>>",
		"<</Type/Pages/Kids[3 0 R]/Count 1>>",
		"<</Type/Page/Parent 2 0 R/MediaBox[0 0 360 140]/Resources<</Font<</F1 4 0 R>>>>/Contents 5 0 R>>",
		"<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>",
	}
	stream := fmt.Sprintf("BT /F1 16 Tf 36 90 Td (%s) Tj ET", text)
	objs = append(objs, fmt.Sprintf("<</Length %d>>stream\n%s\nendstream", len(stream), stream))

	var b strings.Builder
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, 0, len(objs))
	for i, o := range objs {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj%sendobj\n", i+1, o)
	}
	xrefStart := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer<</Size %d/Root 1 0 R>>\nstartxref\n%d\n%%%%EOF", len(objs)+1, xrefStart)
	return []byte(b.String())
}

// demoPDF returns the same minimal valid PDFs DemoApi serves for each binary
// demo route (or certificate path).
func demoPDF(path string) []byte {
	switch path {
	case "/piano/pdf":
		return demoPdfBytes("Delphee demo - piano di studi fittizio")
	case "/iscrizione/domanda":
		return demoPdfBytes("Delphee demo - domanda di iscrizione fittizia")
	case "/prenotazioni/ricevuta":
		return demoPdfBytes("Delphee demo - prenotazione fittizia")
	case "/tasse/ricevuta":
		return demoPdfBytes("Delphee demo - ricevuta fittizia")
	case "/certificati/stampa":
		return demoPdfBytes("Delphee demo - certificato fittizio")
	}
	p := strings.ToLower(path)
	switch {
	case strings.Contains(p, "prenotaz"):
		return demoPdfBytes("Delphee demo - prenotazione fittizia")
	case strings.Contains(p, "certificat"):
		return demoPdfBytes("Delphee demo - certificato fittizio")
	case strings.Contains(p, "piano"):
		return demoPdfBytes("Delphee demo - piano di studi fittizio")
	case strings.Contains(p, "ricevuta"):
		return demoPdfBytes("Delphee demo - ricevuta fittizia")
	case strings.Contains(p, "iscrizione") || strings.Contains(p, "domanda"):
		return demoPdfBytes("Delphee demo - domanda di iscrizione fittizia")
	default:
		return demoPdfBytes("Delphee demo - certificato fittizio")
	}
}
