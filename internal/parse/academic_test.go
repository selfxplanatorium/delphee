package parse

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const testBase = "https://delphi.uniroma2.it"

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	// Fixtures are ISO-8859-1 captured from Delphi; decode each byte to its
	// Unicode code point like the TS tests reading them with "latin1".
	var sb strings.Builder
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

func requireString(t *testing.T, name string, v any) string {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("%s: want string, got %T (%v)", name, v, v)
	}
	return s
}

func requireInt(t *testing.T, name string, v any) int {
	t.Helper()
	n, ok := v.(int)
	if !ok {
		t.Fatalf("%s: want int, got %T (%v)", name, v, v)
	}
	return n
}

func requireFloat(t *testing.T, name string, v any) float64 {
	t.Helper()
	n, ok := v.(float64)
	if !ok {
		t.Fatalf("%s: want float64, got %T (%v)", name, v, v)
	}
	return n
}

func TestUtil(t *testing.T) {
	if got := Clean("  foo\u00a0 bar:"); got != "foo bar" {
		t.Fatalf("Clean = %q", got)
	}
	for _, s := range []string{"", " ", "---", "--", "-", "\u00a0"} {
		if !Empty(s) {
			t.Fatalf("Empty(%q) = false", s)
		}
	}
	if Null("---") != nil || Null(" x ") != "x" {
		t.Fatalf("Null unexpected")
	}
	if Date("nato il 01/02/2000") != "2000-02-01" {
		t.Fatalf("Date unexpected: %v", Date("nato il 01/02/2000"))
	}
	if Date("bad") != nil {
		t.Fatalf("Date bad should be nil")
	}
	if Float("6,5") != 6.5 || Float("---") != nil {
		t.Fatalf("Float unexpected")
	}
	if Int("3 FUORI CORSO") != 3 || Int("nope") != nil {
		t.Fatalf("Int unexpected")
	}
}

func TestAnagrafica(t *testing.T) {
	a := Anagrafica(fixture(t, "datiStudente.real.html"), testBase)
	if got := requireString(t, "cognome", a["cognome"]); !regexp.MustCompile(`^[A-Z]+$`).MatchString(got) {
		t.Fatalf("cognome = %q", got)
	}
	if got := requireString(t, "nome", a["nome"]); !regexp.MustCompile(`^[A-Z]+$`).MatchString(got) {
		t.Fatalf("nome = %q", got)
	}
	if got := requireString(t, "codiceFiscale", a["codiceFiscale"]); !regexp.MustCompile(`^[A-Z0-9]{16}$`).MatchString(got) {
		t.Fatalf("codiceFiscale = %q", got)
	}
	if got := requireString(t, "dataNascita", a["dataNascita"]); !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(got) {
		t.Fatalf("dataNascita = %q", got)
	}
	if got := requireString(t, "email", a["email"]); !regexp.MustCompile(`^[^@]+@[^@]+$`).MatchString(got) {
		t.Fatalf("email = %q", got)
	}
	if a["nazioneCittadinanza"] != "ITALIA" {
		t.Fatalf("nazioneCittadinanza = %v", a["nazioneCittadinanza"])
	}
	if a["skype"] != nil {
		t.Fatalf("skype should be nil, got %#v", a["skype"])
	}
	if got := requireString(t, "matricola", a["matricola"]); !regexp.MustCompile(`^\d{7}$`).MatchString(got) {
		t.Fatalf("matricola = %q", got)
	}
	if got := requireString(t, "codiceCorso", a["codiceCorso"]); !regexp.MustCompile(`^[A-Z0-9]+$`).MatchString(got) {
		t.Fatalf("codiceCorso = %q", got)
	}
	if n := requireInt(t, "annoCorso", a["annoCorso"]); n <= 0 {
		t.Fatalf("annoCorso = %d", n)
	}
	if got := requireString(t, "annoCorsoLabel", a["annoCorsoLabel"]); !regexp.MustCompile(`FUORI CORSO|ANNO`).MatchString(got) {
		t.Fatalf("annoCorsoLabel = %q", got)
	}
	if got := requireString(t, "aaUltimaIscrizione", a["aaUltimaIscrizione"]); !regexp.MustCompile(`^\d{4}/\d{4}$`).MatchString(got) {
		t.Fatalf("aaUltimaIscrizione = %q", got)
	}
	res := a["residenza"].(M)
	if got := requireString(t, "residenza.indirizzo", res["indirizzo"]); !strings.HasPrefix(got, "VIA ") {
		t.Fatalf("residenza.indirizzo = %q", got)
	}
	if got := requireString(t, "residenza.cap", res["cap"]); !regexp.MustCompile(`^\d{5}$`).MatchString(got) {
		t.Fatalf("residenza.cap = %q", got)
	}
	dom := a["domicilio"].(M)
	if dom["comune"] == nil || dom["comune"] == "" {
		t.Fatalf("domicilio.comune = %v", dom["comune"])
	}
	if got := requireString(t, "fotoUrl", a["fotoUrl"]); !strings.Contains(got, "/Foto/visualizzaFoto") {
		t.Fatalf("fotoUrl = %q", got)
	}
	if a["statoCarriera"] != nil || a["laurea"] != nil {
		t.Fatalf("statoCarriera/laurea should be nil")
	}
}

func TestDashboard(t *testing.T) {
	d := Dashboard(fixture(t, "dashboard.real.html"))
	if d["statoCarriera"] != "Carriera studente conclusa" {
		t.Fatalf("statoCarriera = %v", d["statoCarriera"])
	}
	l, ok := d["laurea"].(M)
	if !ok {
		t.Fatalf("laurea = %#v", d["laurea"])
	}
	if got := requireString(t, "laurea.data", l["data"]); !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(got) {
		t.Fatalf("laurea.data = %q", got)
	}
	if got := requireString(t, "laurea.votazione", l["votazione"]); !regexp.MustCompile(`^\d{3}/110$`).MatchString(got) {
		t.Fatalf("laurea.votazione = %q", got)
	}
	active := Dashboard("<body>Carriera studente conclusa — Conseguita laurea triennale in LINGUE</body>")
	if active["laurea"] != nil || active["statoCarriera"] != nil {
		t.Fatalf("active dashboard should have null laurea/statoCarriera: %#v", active)
	}
}

func TestCarriera(t *testing.T) {
	c := Carriera(fixture(t, "esamiVerbalizzati.real.html"))
	h := c["header"].(M)
	if got := requireString(t, "header.matricola", h["matricola"]); !regexp.MustCompile(`^\d{7}$`).MatchString(got) {
		t.Fatalf("matricola = %q", got)
	}
	r := c["rendimento"].(M)
	if requireInt(t, "esamiValidi", r["esamiValidi"]) <= 0 {
		t.Fatalf("esamiValidi = %v", r["esamiValidi"])
	}
	if requireInt(t, "cfuEsamiValidi", r["cfuEsamiValidi"]) <= 0 {
		t.Fatalf("cfuEsamiValidi = %v", r["cfuEsamiValidi"])
	}
	if m := requireFloat(t, "mediaAritmetica", r["mediaAritmetica"]); m <= 0 || m >= 31 {
		t.Fatalf("mediaAritmetica = %v", m)
	}
	esami := c["esami"].([]M)
	if len(esami) <= 10 {
		t.Fatalf("esami len = %d", len(esami))
	}
	var lode, idoneo, giudizio, failed bool
	for _, e := range esami {
		if v, ok := e["voto"].(M); ok && v["tipo"] == "trentesimi" && v["lode"] == true {
			lode = true
			if e["votoLabel"] != "30 e lode" {
				t.Fatalf("lode label = %v", e["votoLabel"])
			}
		}
		if e["stato"] == "idoneo" {
			idoneo = true
		}
		if e["stato"] == "non_superato" {
			failed = true
		}
		label, _ := e["votoLabel"].(string)
		if label == "OTTIMO" || label == "BUONO" || label == "DISTINTO" {
			giudizio = true
			if e["stato"] != "superato" || e["isPartial"] != false {
				t.Fatalf("giudizio row = %#v", e)
			}
		}
	}
	if !lode {
		t.Fatal("missing 30 e lode")
	}
	if !idoneo {
		t.Fatal("missing idoneo")
	}
	if !giudizio {
		t.Fatal("missing giudizio")
	}
	if !failed {
		t.Fatal("missing non_superato")
	}
	first := esami[0]
	if got := requireString(t, "esami[0].votoLabel", first["votoLabel"]); !regexp.MustCompile(`^\d{2}/30$`).MatchString(got) {
		t.Fatalf("esami[0].votoLabel = %q", got)
	}
	if first["stato"] != "superato" {
		t.Fatalf("esami[0].stato = %v", first["stato"])
	}
}

func TestVerbali(t *testing.T) {
	v := Verbali(fixture(t, "verbaliNonChiusi.real.html"))
	h := v["header"].(M)
	if got := requireString(t, "header.matricola", h["matricola"]); !regexp.MustCompile(`^\d{7}$`).MatchString(got) {
		t.Fatalf("matricola = %q", got)
	}
	if got := requireString(t, "header.studente", h["studente"]); !regexp.MustCompile(`^[A-Z]+ [A-Z]+$`).MatchString(got) {
		t.Fatalf("studente = %q", got)
	}
	if h["cdl"] == nil || h["cdl"] == "" {
		t.Fatalf("cdl = %v", h["cdl"])
	}
	verbali := v["verbali"].([]M)
	if len(verbali) != 1 {
		t.Fatalf("verbali len = %d", len(verbali))
	}
	row := verbali[0]
	if row["nome"] == nil {
		t.Fatal("nome nil")
	}
	if got := requireString(t, "docente", row["docente"]); !regexp.MustCompile(`^[A-Z]+ [A-Z]+$`).MatchString(got) {
		t.Fatalf("docente = %q", got)
	}
	if got := requireString(t, "annoAccademico", row["annoAccademico"]); !regexp.MustCompile(`^\d{4}/\d{4}$`).MatchString(got) {
		t.Fatalf("annoAccademico = %q", got)
	}
	if got := requireString(t, "data", row["data"]); !regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`).MatchString(got) {
		t.Fatalf("data = %q", got)
	}
	if requireFloat(t, "cfu", row["cfu"]) <= 0 {
		t.Fatalf("cfu = %v", row["cfu"])
	}
	if got := requireString(t, "verbale", row["verbale"]); !regexp.MustCompile(`^[A-Z0-9-]+$`).MatchString(got) {
		t.Fatalf("verbale = %q", got)
	}
}

func TestPendenti(t *testing.T) {
	p := Pendenti(fixture(t, "esamiPendenti.real.html"))
	h := p["header"].(M)
	if got := requireString(t, "header.matricola", h["matricola"]); !regexp.MustCompile(`^\d{7}$`).MatchString(got) {
		t.Fatalf("matricola = %q", got)
	}
	if h["cdl"] == nil || h["cdl"] == "" {
		t.Fatalf("cdl = %v", h["cdl"])
	}
	esami, ok := p["esami"].([]M)
	if !ok {
		t.Fatalf("esami type = %T", p["esami"])
	}
	if len(esami) != 0 {
		t.Fatalf("esami len = %d", len(esami))
	}
}
