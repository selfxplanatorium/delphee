package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	replayMatricola       = "9000001"
	replayPassword        = "synthetic-pass"
	replaySessionID       = "replay-session"
	replayWarmupPath      = "/totem/jsp/Iscrizioni/autenticazione.jsp"
	replayLoginPath       = "/totem/jsp/Iscrizioni/sStudentiLoginIntro.jsp"
	replayTranscriptPath  = "/totem/jsp/Iscrizioni/esamiVerbalizzati.jsp"
	replayAnagraficaPath  = "/totem/jsp/Iscrizioni/datiStudente.jsp"
	replayDashboardPath   = "/totem/jsp/Iscrizioni/sStudentiLaureatiLogin.jsp"
	replayHomePath        = "/totem/jsp/Iscrizioni/homeStudenti.jsp"
	replayPianoPath       = "/totem/jsp/studenti/pianoDiStudi/index.jsp"
	replayLoginFormMarker = `<html><body><form><input type="password" name="password"></form></body></html>`
	replayPianoHTML       = `<!doctype html>
<html><body>
<span id="cdl">INGEGNERIA DI PROVA</span>
<span id="anno">1</span>
<table>
<tr><th>Codice</th><th>Insegnamento</th><th>CFU</th><th>Anno</th><th>Stato</th></tr>
<tr><td>00000001</td><td>ESAME DI PROVA</td><td>6</td><td>1</td><td>Superato</td></tr>
</table>
</body></html>`
)

type replayCounts struct {
	warmups     atomic.Int32
	logins      atomic.Int32
	transcripts atomic.Int32
	anagrafica  atomic.Int32
	dashboard   atomic.Int32
	home        atomic.Int32
	piano       atomic.Int32
}

type replayResult struct {
	status int
	body   []byte
	err    error
}

func replayFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("tests", "fixtures", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func replayFetch(client *http.Client, method, target, token string, body []byte) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, target, reader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, data, nil
}

func replayRequest(t *testing.T, client *http.Client, method, target, token string, body []byte) (int, []byte) {
	t.Helper()
	status, data, err := replayFetch(client, method, target, token, body)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	return status, data
}

func replayDecode(t *testing.T, body []byte, out any) {
	t.Helper()
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatalf("decode response %q: %v", body, err)
	}
}

func replayHasSession(r *http.Request) bool {
	cookie, err := r.Cookie("JSESSIONID")
	return err == nil && cookie.Value == replaySessionID
}

func replayDelphiServer(t *testing.T, transcript, anagrafica []byte) (*httptest.Server, *replayCounts) {
	t.Helper()
	counts := &replayCounts{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case replayWarmupPath:
			counts.warmups.Add(1)
			if got := r.URL.Query().Get("language"); got != "IT" {
				t.Errorf("warmup language = %q, want IT", got)
			}
			http.SetCookie(w, &http.Cookie{Name: "warm", Value: "1", Path: "/"})
			w.Header().Set("Content-Type", "text/html; charset=windows-1252")
			_, _ = io.WriteString(w, "warmup")
		case replayLoginPath:
			counts.logins.Add(1)
			if r.Method != http.MethodPost {
				t.Errorf("login method = %s, want POST", r.Method)
			}
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			warm, err := r.Cookie("warm")
			if err != nil || warm.Value != "1" {
				t.Errorf("login missing warmup cookie: %v", err)
			}
			if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
				t.Errorf("login content-type = %q", r.Header.Get("Content-Type"))
			}
			if r.PostForm.Get("login") != replayMatricola ||
				r.PostForm.Get("password") != replayPassword ||
				r.PostForm.Get("entra") != "Entra" {
				t.Errorf("login form = %v", r.PostForm)
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(w, "credenziali errate "+replayLoginFormMarker)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: replaySessionID, Path: "/"})
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html><body>Area studenti</body></html>")
		case replayTranscriptPath:
			if !replayHasSession(r) {
				t.Errorf("transcript requested without session cookie")
				http.Error(w, "missing session", http.StatusUnauthorized)
				return
			}
			counts.transcripts.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
			_, _ = w.Write(transcript)
		case replayAnagraficaPath:
			if !replayHasSession(r) {
				t.Errorf("anagrafica requested without session cookie")
				http.Error(w, "missing session", http.StatusUnauthorized)
				return
			}
			counts.anagrafica.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
			_, _ = w.Write(anagrafica)
		case replayDashboardPath:
			if !replayHasSession(r) {
				t.Errorf("dashboard requested without session cookie")
				http.Error(w, "missing session", http.StatusUnauthorized)
				return
			}
			counts.dashboard.Add(1)
			w.Header().Set("Location", replayHomePath)
			w.WriteHeader(http.StatusFound)
		case replayHomePath:
			counts.home.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, "<html><body>home</body></html>")
		case replayPianoPath:
			if !replayHasSession(r) {
				t.Errorf("piano requested without session cookie")
				http.Error(w, "missing session", http.StatusUnauthorized)
				return
			}
			counts.piano.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(w, replayPianoHTML)
		default:
			if strings.Contains(r.URL.Path, "visualizzaFoto") {
				if !replayHasSession(r) {
					t.Errorf("photo requested without session cookie")
					http.Error(w, "missing session", http.StatusUnauthorized)
					return
				}
				w.Header().Set("Content-Type", "image/jpeg")
				_, _ = w.Write([]byte{0xff, 0xd8, 0xff, 0xd9})
				return
			}
			t.Errorf("unexpected Delphi request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, counts
}

func replayValidateCarriera(t *testing.T, body []byte) {
	t.Helper()
	var carriera map[string]any
	replayDecode(t, body, &carriera)
	header, ok := carriera["header"].(map[string]any)
	if !ok || header["matricola"] != "0000001" {
		t.Fatalf("carriera header = %#v", carriera["header"])
	}
	esami, ok := carriera["esami"].([]any)
	if !ok || len(esami) <= 10 {
		t.Fatalf("carriera esami len = %d, want > 10", len(esami))
	}
	rendimento, ok := carriera["rendimento"].(map[string]any)
	if !ok {
		t.Fatalf("carriera rendimento = %#v", carriera["rendimento"])
	}
	if v, ok := rendimento["esamiValidi"].(float64); !ok || v <= 0 {
		t.Fatalf("carriera esamiValidi = %#v", rendimento["esamiValidi"])
	}
}

func TestReplayServerIntegration(t *testing.T) {
	transcript := replayFixture(t, "esamiVerbalizzati.real.html")
	anagrafica := replayFixture(t, "datiStudente.real.html")
	delphi, counts := replayDelphiServer(t, transcript, anagrafica)

	app := newServer(delphi.URL, false)
	defer app.Close()
	front := httptest.NewServer(app)
	defer front.Close()

	// Upstream requests are paced by the 1.2s portal throttle, so requests
	// through /anagrafica can span several gaps.
	client := &http.Client{Timeout: 30 * time.Second}

	loginBody := []byte(fmt.Sprintf(`{"matricola":%q,"password":%q}`, replayMatricola, replayPassword))
	status, body := replayRequest(t, client, http.MethodPost, front.URL+"/session/login", "", loginBody)
	if status != http.StatusOK {
		t.Fatalf("login status = %d, body = %s", status, body)
	}
	var login struct {
		Token     string `json:"token"`
		State     string `json:"state"`
		Matricola string `json:"matricola"`
	}
	replayDecode(t, body, &login)
	if login.Token == "" || login.State != "logged_in" || login.Matricola != replayMatricola {
		t.Fatalf("login response = %#v", login)
	}

	// Two concurrent reads of the same cold cache key must coalesce into one
	// upstream transcript fetch.
	beforeTranscript := counts.transcripts.Load()
	start := make(chan struct{})
	results := make(chan replayResult, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			status, body, err := replayFetch(client, http.MethodGet, front.URL+"/carriera", login.Token, nil)
			results <- replayResult{status: status, body: body, err: err}
		}()
	}
	close(start)
	for i := 0; i < 2; i++ {
		res := <-results
		if res.err != nil {
			t.Fatalf("concurrent /carriera: %v", res.err)
		}
		if res.status != http.StatusOK {
			t.Fatalf("concurrent /carriera status = %d, body = %s", res.status, res.body)
		}
		replayValidateCarriera(t, res.body)
	}
	if got := counts.transcripts.Load() - beforeTranscript; got != 1 {
		t.Fatalf("concurrent /carriera upstream fetches = %d, want 1", got)
	}

	// /carriera/esami reads the cached transcript instead of refetching it.
	beforeTranscript = counts.transcripts.Load()
	status, body = replayRequest(t, client, http.MethodGet, front.URL+"/carriera/esami", login.Token, nil)
	if status != http.StatusOK {
		t.Fatalf("/carriera/esami status = %d, body = %s", status, body)
	}
	if got := counts.transcripts.Load() - beforeTranscript; got != 0 {
		t.Fatalf("/carriera/esami upstream fetches = %d, want 0", got)
	}
	var esamiResp struct {
		Esami   []map[string]any `json:"esami"`
		Summary struct {
			Totale int `json:"totale"`
		} `json:"summary"`
	}
	replayDecode(t, body, &esamiResp)
	if len(esamiResp.Esami) <= 10 || esamiResp.Summary.Totale != len(esamiResp.Esami) {
		t.Fatalf("/carriera/esami response esami=%d totale=%d", len(esamiResp.Esami), esamiResp.Summary.Totale)
	}

	// refresh=1 drops the cached transcript and loads it again.
	beforeTranscript = counts.transcripts.Load()
	status, body = replayRequest(t, client, http.MethodGet, front.URL+"/carriera?refresh=1", login.Token, nil)
	if status != http.StatusOK {
		t.Fatalf("refresh /carriera status = %d, body = %s", status, body)
	}
	if got := counts.transcripts.Load() - beforeTranscript; got != 1 {
		t.Fatalf("refresh /carriera upstream fetches = %d, want 1", got)
	}
	replayValidateCarriera(t, body)

	// /anagrafica reads the profile fixture and inspects the dashboard redirect
	// without following it to homeStudenti.jsp.
	status, body = replayRequest(t, client, http.MethodGet, front.URL+"/anagrafica", login.Token, nil)
	if status != http.StatusOK {
		t.Fatalf("/anagrafica status = %d, body = %s", status, body)
	}
	var anag map[string]any
	replayDecode(t, body, &anag)
	if anag["cognome"] != "ROSSI" || anag["nome"] != "MARIO" || anag["matricola"] != "0000001" {
		t.Fatalf("/anagrafica profile = %#v", anag)
	}
	if anag["statoCarriera"] != nil || anag["laurea"] != nil {
		t.Fatalf("/anagrafica dashboard fields leaked through redirect: stato=%#v laurea=%#v", anag["statoCarriera"], anag["laurea"])
	}
	if counts.anagrafica.Load() == 0 || counts.dashboard.Load() == 0 {
		t.Fatalf("anagrafica calls=%d dashboard calls=%d, want both > 0", counts.anagrafica.Load(), counts.dashboard.Load())
	}
	if counts.home.Load() != 0 {
		t.Fatalf("dashboard redirect followed %d times, want 0", counts.home.Load())
	}

	// /piano falls back to Delphi's static study-plan table when there is no
	// GOMP redirect.
	status, body = replayRequest(t, client, http.MethodGet, front.URL+"/piano", login.Token, nil)
	if status != http.StatusOK {
		t.Fatalf("/piano status = %d, body = %s", status, body)
	}
	var piano map[string]any
	replayDecode(t, body, &piano)
	if piano["cdl"] != "INGEGNERIA DI PROVA" || piano["annoCorso"] != "1" {
		t.Fatalf("/piano header = cdl:%#v anno:%#v", piano["cdl"], piano["annoCorso"])
	}
	piani, ok := piano["piani"].([]any)
	if !ok || len(piani) != 0 {
		t.Fatalf("/piano piani = %#v, want empty array", piano["piani"])
	}
	pianoEsami, ok := piano["esami"].([]any)
	if !ok || len(pianoEsami) != 1 {
		t.Fatalf("/piano esami = %#v, want one row", piano["esami"])
	}
	firstPianoEsame, ok := pianoEsami[0].(map[string]any)
	if !ok || firstPianoEsame["nome"] != "ESAME DI PROVA" || firstPianoEsame["stato"] != "superato" {
		t.Fatalf("/piano esame[0] = %#v", pianoEsami[0])
	}
	if composer, ok := piano["composerUrl"].(string); !ok || !strings.Contains(composer, replayPianoPath) {
		t.Fatalf("/piano composerUrl = %#v", piano["composerUrl"])
	}
	if piano["esamiDa"] != nil {
		t.Fatalf("/piano esamiDa = %#v, want nil", piano["esamiDa"])
	}
	if counts.piano.Load() == 0 {
		t.Fatal("/piano did not request the static Delphi page")
	}

	// Logout removes the token; later requests with it are rejected without
	// contacting Delphi.
	beforeTranscript = counts.transcripts.Load()
	status, body = replayRequest(t, client, http.MethodPost, front.URL+"/session/logout", login.Token, nil)
	if status != http.StatusOK {
		t.Fatalf("/session/logout status = %d, body = %s", status, body)
	}
	status, body = replayRequest(t, client, http.MethodGet, front.URL+"/carriera", login.Token, nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("/carriera after logout status = %d, body = %s", status, body)
	}
	if got := counts.transcripts.Load() - beforeTranscript; got != 0 {
		t.Fatalf("post-logout /carriera upstream fetches = %d, want 0", got)
	}

	if got := counts.warmups.Load(); got != 1 {
		t.Fatalf("warmup requests = %d, want 1", got)
	}
	if got := counts.logins.Load(); got != 1 {
		t.Fatalf("login requests = %d, want 1", got)
	}
}
