package main

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/selfxplanatorium/delphee/internal/portal"
)

// api is one in-flight protected request. The session caller already
// serializes requests per session and maps returned errors to HTTP responses.
type api struct {
	ctx   context.Context
	s     *session
	now   time.Time
	stale bool
}

type cacheEntry struct {
	value     any
	ttl       time.Duration
	updatedAt time.Time
	seq       uint64
}

const (
	apiCacheMax = 128

	apiTTL24h = 24 * time.Hour
	apiTTL1h  = time.Hour
	apiTTL5m  = 5 * time.Minute
)

var (
	apiDigitsRe      = regexp.MustCompile(`^\d{1,12}$`)
	apiCertPathRe    = regexp.MustCompile(`^[\w-]+\.jsp$`)
	apiServicePathRe = regexp.MustCompile(`^/totem/[\w./-]*\.jsp(\?|$)`)
	apiRefreshBases  = map[string]string{
		"/carriera":       "carriera",
		"/carriera/esami": "carriera",
		"/piano":          "piano",
		"/anagrafica":     "anagrafica",
		"/tasse":          "bollettini",
		"/servizi":        "servizi",
		"/certificati":    "certificati",
		"/verbali":        "verbali",
		"/esami-pendenti": "esami-pendenti",
		"/prenotazioni":   "prenotazioni",
		"/tasse/isee":     "isee",
		"/corsi":          "corsi",
	}
	apiRefreshMultiBases = map[string][]string{
		"/carriera/insights": {"carriera", "piano", "prenotazioni", "bollettini", "anagrafica", "isee"},
		"/carriera/sessione": {"piano", "prenotazioni"},
	}
)

func apiOne(q url.Values, key string) (string, bool) {
	if q == nil {
		return "", false
	}
	values, ok := q[key]
	if !ok || len(values) != 1 {
		return "", false
	}
	return values[0], true
}

func apiParseRef(q url.Values) (liveRef, bool) {
	id, okID := apiOne(q, "id")
	index, okIndex := apiOne(q, "index")
	ordine, okOrdine := apiOne(q, "ordine")
	if !okID || !okIndex || !okOrdine ||
		!apiDigitsRe.MatchString(id) ||
		!apiDigitsRe.MatchString(index) ||
		!apiDigitsRe.MatchString(ordine) {
		return liveRef{}, false
	}
	return liveRef{id: id, index: index, ordine: ordine}, true
}

func apiValidServicePath(path string) bool {
	return path != "" && !strings.Contains(path, "..") && apiServicePathRe.MatchString(path)
}

func apiIsGet(r *http.Request) bool {
	return r.Method == http.MethodGet || r.Method == http.MethodHead
}

func apiRequestCanceled(ctx context.Context, err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if ctx != nil {
		ctxErr := ctx.Err()
		if errors.Is(ctxErr, context.Canceled) || errors.Is(ctxErr, context.DeadlineExceeded) {
			return true
		}
	}
	return false
}

func (a *api) cacheSpec(path string, q url.Values) (string, time.Duration, bool) {
	switch path {
	case "/carriera":
		return "carriera", 0, true
	case "/anagrafica":
		return "anagrafica", apiTTL24h, true
	case "/piano":
		return "piano", apiTTL24h, true
	case "/tasse":
		return "bollettini", apiTTL1h, true
	case "/servizi":
		return "servizi", apiTTL24h, true
	case "/certificati":
		return "certificati", apiTTL1h, true
	case "/verbali":
		return "verbali", apiTTL5m, true
	case "/esami-pendenti":
		return "esami-pendenti", apiTTL5m, true
	case "/prenotazioni":
		return "prenotazioni", apiTTL5m, true
	case "/tasse/isee":
		return "isee", apiTTL1h, true
	case "/corsi":
		return "corsi", apiTTL1h, true
	case "/appelli":
		if insegnamento := strings.TrimSpace(q.Get("insegnamento")); insegnamento != "" {
			return "appelli:" + insegnamento, apiTTL5m, true
		}
		anno := strings.TrimSpace(q.Get("anno"))
		if anno == "" {
			anno = currentAA(a.now)
		}
		sessione := strings.TrimSpace(q.Get("sessione"))
		if sessione == "" {
			sessione = "TUTTE"
		}
		iniziale := strings.TrimSpace(q.Get("iniziale"))
		if iniziale == "" {
			iniziale = "-1"
		}
		datainizio := strings.TrimSpace(q.Get("datainizio"))
		datafine := strings.TrimSpace(q.Get("datafine"))
		key := "calendario:" + url.Values{"anno": {anno}, "sessione": {sessione}, "iniziale": {iniziale}, "datainizio": {datainizio}, "datafine": {datafine}}.Encode()
		return key, apiTTL5m, true
	case "/appelli/info":
		return "info-insegnamento:" + q.Get("idCorIns"), apiTTL24h, true
	case "/prenotazioni/dettaglio":
		return "prenotazione:" + q.Get("id"), apiTTL5m, true
	case "/servizi/dettaglio", "/servizi/genera":
		return "", 0, false
	default:
		return "", 0, false
	}
}

func apiEntryExpired(entry cacheEntry, now time.Time) bool {
	if entry.ttl <= 0 {
		return false
	}
	return now.After(entry.updatedAt.Add(entry.ttl))
}

func (a *api) storeEntry(key string, value any, ttl time.Duration, now time.Time) {
	if a.s.cache == nil {
		a.s.cache = make(map[string]cacheEntry)
	}
	a.s.cacheSeq++
	a.s.cache[key] = cacheEntry{
		value:     value,
		ttl:       ttl,
		updatedAt: now,
		seq:       a.s.cacheSeq,
	}
	for len(a.s.cache) > apiCacheMax {
		a.evictOldest()
	}
}

func (a *api) evictOldest() {
	var victimKey string
	var victim cacheEntry
	found := false
	for key, entry := range a.s.cache {
		if !found || entry.seq < victim.seq {
			victimKey = key
			victim = entry
			found = true
		}
	}
	if found {
		delete(a.s.cache, victimKey)
	}
}

// get returns a cached raw source, loading it live on a miss. Expired entries
// stay in memory for stale fallback unless the failure is invalid credentials
// or cancellation. Demo sessions bypass the cache and never reach Delphi.
func (a *api) get(path string, q url.Values) (any, error) {
	if a.s.demo {
		return demoData(path, q, a.now)
	}

	key, ttl, cacheable := a.cacheSpec(path, q)
	if !cacheable {
		return a.live(path, q)
	}

	entry, found := a.s.cache[key]
	if found && !apiEntryExpired(entry, a.now) {
		return entry.value, nil
	}

	value, err := a.live(path, q)
	if err != nil {
		if errors.Is(err, portal.ErrCredentials) || apiRequestCanceled(a.ctx, err) {
			return nil, err
		}
		if found {
			a.stale = true
			return entry.value, nil
		}
		return nil, err
	}

	a.storeEntry(key, value, ttl, a.now)
	return value, nil
}

func (a *api) deletePrefix(prefix string) {
	for key := range a.s.cache {
		if strings.HasPrefix(key, prefix) {
			delete(a.s.cache, key)
		}
	}
}

func (a *api) refresh(path string, q url.Values) {
	if base, ok := apiRefreshBases[path]; ok {
		delete(a.s.cache, base)
	}
	for _, base := range apiRefreshMultiBases[path] {
		delete(a.s.cache, base)
	}
	switch path {
	case "/carriera/sessione":
		a.deletePrefix("calendario:")
	case "/appelli":
		if q.Get("insegnamento") != "" {
			a.deletePrefix("appelli:")
		} else {
			a.deletePrefix("calendario:")
		}
	}
}

func (a *api) writeData(w http.ResponseWriter, status int, v any) {
	if a.stale {
		w.Header().Set("X-Cache-Stale", "true")
	}
	writeJSON(w, status, v)
}

func (a *api) serveSource(w http.ResponseWriter, path string, q url.Values) error {
	v, err := a.get(path, q)
	if err != nil {
		return err
	}
	a.writeData(w, http.StatusOK, v)
	return nil
}

func (a *api) serveDerived(w http.ResponseWriter, path string, q url.Values) error {
	v, err := a.derived(path, q)
	if err != nil {
		return err
	}
	if strings.HasSuffix(path, ".ics") {
		body, ok := v.(string)
		if !ok {
			return errors.New("api: ICS response is not a string")
		}
		filename := "esami-prenotati.ics"
		if path == "/carriera/sessione.ics" {
			filename = "sessione-pianificata.ics"
		}
		w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
		w.WriteHeader(http.StatusOK)
		_, err = w.Write([]byte(body))
		return err
	}
	a.writeData(w, http.StatusOK, v)
	return nil
}

func (a *api) serveDocument(w http.ResponseWriter, r *http.Request, path, filename string) error {
	var body []byte
	if a.s.demo {
		body = demoPDF(path)
	} else {
		data, err := a.document(path, r.URL.Query())
		if err != nil {
			return err
		}
		body = data
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": filename}))
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(body)
	return err
}

func apiCertFilename(path, tipo string) string {
	base := strings.TrimSuffix(path, ".jsp")
	if tipo != "" {
		return "certificato-" + base + "-" + tipo + ".pdf"
	}
	return "certificato-" + base + ".pdf"
}

func (a *api) serve(w http.ResponseWriter, r *http.Request) error {
	if r == nil || r.URL == nil {
		return errors.New("api: invalid request")
	}
	path := r.URL.Path
	if isMirror(path) {
		return a.mirror(w, r)
	}
	allowed := apiIsGet(r)
	if path == "/servizi/genera" {
		allowed = r.Method == http.MethodPost
	}
	if !allowed {
		http.NotFound(w, r)
		return nil
	}
	q := r.URL.Query()
	if r.Method == http.MethodGet && q.Get("refresh") == "1" {
		a.refresh(path, q)
	}

	switch path {
	case "/carriera", "/anagrafica", "/piano", "/tasse", "/servizi",
		"/certificati", "/verbali", "/esami-pendenti", "/prenotazioni",
		"/tasse/isee", "/corsi", "/appelli":
		return a.serveSource(w, path, q)

	case "/appelli/info":
		id, ok := apiOne(q, "idCorIns")
		if !ok || !apiDigitsRe.MatchString(id) {
			writeJSON(w, http.StatusBadRequest, M{"error": "invalid_insegnamento"})
			return nil
		}
		return a.serveSource(w, path, q)

	case "/prenotazioni/dettaglio":
		if _, ok := apiParseRef(q); !ok {
			writeJSON(w, http.StatusBadRequest, M{"error": "invalid_prenotazione"})
			return nil
		}
		return a.serveSource(w, path, q)

	case "/carriera/esami", "/carriera/insights", "/carriera/sessione", "/prenotazioni/dossier":
		if path == "/prenotazioni/dossier" {
			if _, ok := apiParseRef(q); !ok {
				writeJSON(w, http.StatusBadRequest, M{"error": "invalid_prenotazione"})
				return nil
			}
		}
		return a.serveDerived(w, path, q)

	case "/carriera/sessione.ics", "/prenotazioni/calendario.ics":
		return a.serveDerived(w, path, q)

	case "/servizi/dettaglio":
		if !apiValidServicePath(strings.TrimSpace(q.Get("path"))) {
			writeJSON(w, http.StatusBadRequest, M{"error": "invalid_path"})
			return nil
		}
		return a.serveSource(w, path, q)

	case "/servizi/genera":
		if !apiValidServicePath(strings.TrimSpace(q.Get("path"))) ||
			!apiValidServicePath(strings.TrimSpace(q.Get("ctx"))) {
			writeJSON(w, http.StatusBadRequest, M{"error": "invalid_path"})
			return nil
		}
		return a.serveSource(w, path, q)

	case "/piano/pdf":
		ps, ok := apiOne(q, "ps")
		if !ok || !planPSRe.MatchString(ps) {
			writeJSON(w, http.StatusBadRequest, M{"error": "invalid_piano"})
			return nil
		}
		filename := "piano-" + ps[:8] + ".pdf"
		return a.serveDocument(w, r, path, filename)

	case "/iscrizione/domanda":
		return a.serveDocument(w, r, path, "domanda-iscrizione.pdf")

	case "/prenotazioni/ricevuta":
		ref, ok := apiParseRef(q)
		if !ok {
			writeJSON(w, http.StatusBadRequest, M{"error": "invalid_prenotazione"})
			return nil
		}
		filename := "prenotazione-" + ref.id + ".pdf"
		return a.serveDocument(w, r, path, filename)

	case "/tasse/ricevuta":
		bollettinoID := q.Get("bollettinoId")
		if bollettinoID == "" {
			writeJSON(w, http.StatusBadRequest, M{"error": "missing_bollettinoId"})
			return nil
		}
		filename := "ricevuta-" + bollettinoID + ".pdf"
		return a.serveDocument(w, r, path, filename)

	case "/certificati/stampa":
		certPath := q.Get("path")
		if certPath == "" {
			writeJSON(w, http.StatusBadRequest, M{"error": "missing_path"})
			return nil
		}
		if !apiCertPathRe.MatchString(certPath) {
			writeJSON(w, http.StatusBadRequest, M{"error": "invalid_path"})
			return nil
		}
		filename := apiCertFilename(certPath, q.Get("tipo"))
		if a.s.demo {
			filename = "demo-" + strings.TrimSuffix(certPath, ".jsp") + ".pdf"
		}
		return a.serveDocument(w, r, path, filename)

	default:
		http.NotFound(w, r)
		return nil
	}
}
