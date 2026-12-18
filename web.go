package main

import (
	"embed"
	"net/http"
	"strconv"
	"strings"
)

//go:embed web/index.html web/privacy.html web/progetto.html
//go:embed src/server/static/styles.css src/server/static/app.js src/server/static/delphee-mark.svg src/server/static/unilogo.svg src/server/static/film-grain.png
var webAssets embed.FS

var webRoutes = map[string]struct {
	file        string
	contentType string
	html        bool
}{
	"/":                        {"web/index.html", "text/html; charset=utf-8", true},
	"/privacy":                 {"web/privacy.html", "text/html; charset=utf-8", true},
	"/progetto":                {"web/progetto.html", "text/html; charset=utf-8", true},
	"/static/styles.css":       {"src/server/static/styles.css", "text/css; charset=utf-8", false},
	"/static/app.js":           {"src/server/static/app.js", "text/javascript; charset=utf-8", false},
	"/static/delphee-mark.svg": {"src/server/static/delphee-mark.svg", "image/svg+xml", false},
	"/static/unilogo.svg":      {"src/server/static/unilogo.svg", "image/svg+xml", false},
	"/static/film-grain.png":   {"src/server/static/film-grain.png", "image/png", false},
}

func serveWeb(w http.ResponseWriter, r *http.Request, nonce, _ string) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	route, ok := webRoutes[r.URL.Path]
	if !ok {
		return false
	}
	body, err := webAssets.ReadFile(route.file)
	if err != nil {
		return false
	}
	if route.html {
		s := string(body)
		s = strings.ReplaceAll(s, "{{NONCE}}", nonce)
		body = []byte(s)
	}
	w.Header().Set("Content-Type", route.contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
	return true
}
