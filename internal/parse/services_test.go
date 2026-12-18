package parse

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const svcTestBase = "https://delphi.uniroma2.it"

func svcFixture(t *testing.T, name string) string {
	t.Helper()
	paths := []string{
		filepath.Join("..", "..", "tests", "fixtures", name),
		filepath.Join("tests", "fixtures", name),
	}
	var raw []byte
	var err error
	for _, p := range paths {
		raw, err = os.ReadFile(p)
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	// Fixtures are ISO-8859-1, matching the TS readFileSync(..., "latin1")
	// contract. Decode byte-for-byte into Unicode code points.
	var b strings.Builder
	b.Grow(len(raw))
	for _, c := range raw {
		b.WriteRune(rune(c))
	}
	return b.String()
}

func svcMap(t *testing.T, v any) M {
	t.Helper()
	m, ok := v.(M)
	if !ok {
		t.Fatalf("expected map, got %T (%v)", v, v)
	}
	return m
}

func svcSlice(t *testing.T, v any) []M {
	t.Helper()
	s, ok := v.([]M)
	if !ok {
		t.Fatalf("expected []map, got %T (%v)", v, v)
	}
	return s
}

func svcStr(t *testing.T, v any) string {
	t.Helper()
	s, ok := v.(string)
	if !ok {
		t.Fatalf("expected string, got %T (%v)", v, v)
	}
	return s
}

func svcRequiredStr(t *testing.T, m M, key string) string {
	t.Helper()
	v, ok := m[key]
	if !ok || v == nil {
		t.Fatalf("expected non-nil %q in %v", key, m)
	}
	return svcStr(t, v)
}

func svcContainsMatching(list []M, re *regexp.Regexp, key string) M {
	for _, item := range list {
		if s, ok := item[key].(string); ok && re.MatchString(s) {
			return item
		}
	}
	return nil
}

func TestBollettini(t *testing.T) {
	doc := Bollettini(svcFixture(t, "situazioneRateNew.real.html"))

	studente := svcMap(t, doc["studente"])
	if !regexp.MustCompile(`^\d{7}$`).MatchString(svcRequiredStr(t, studente, "matricola")) {
		t.Fatalf("unexpected matricola: %v", studente["matricola"])
	}
	iscrizione := svcMap(t, doc["iscrizione"])
	if !regexp.MustCompile(`^\d{4}/\d{4}$`).MatchString(svcRequiredStr(t, iscrizione, "anno")) {
		t.Fatalf("unexpected iscrizione anno: %v", iscrizione["anno"])
	}
	if iscrizione["tipo"] == nil || iscrizione["tipo"] == "" {
		t.Fatalf("expected iscrizione tipo, got %v", iscrizione["tipo"])
	}

	anni := svcSlice(t, doc["anni"])
	if len(anni) < 2 {
		t.Fatalf("expected at least 2 anni, got %d", len(anni))
	}
	isee := svcRequiredStr(t, anni[0], "isee")
	if !regexp.MustCompile(`^\d+$`).MatchString(isee) {
		t.Fatalf("unexpected isee: %q", isee)
	}

	var paid M
	for _, anno := range anni {
		for _, rata := range svcSlice(t, anno["rate"]) {
			for _, boll := range svcSlice(t, rata["bollettini"]) {
				if r, ok := boll["ricevuta"].(M); ok {
					if _, ok := r["bollettinoId"].(string); ok && paid == nil {
						paid = boll
					}
				}
			}
		}
	}
	if paid == nil {
		t.Fatal("expected a paid bollettino with ricevuta.bollettinoId")
	}
	importo, ok := paid["importo"].(float64)
	if !ok || importo <= 0 {
		t.Fatalf("unexpected bollettino importo: %v", paid["importo"])
	}
	if convalidato, _ := paid["convalidatoPagoPa"].(bool); !convalidato {
		t.Fatalf("expected convalidatoPagoPa true, got %v", paid["convalidatoPagoPa"])
	}
	ricevuta := svcMap(t, paid["ricevuta"])
	if !regexp.MustCompile(`^\d+$`).MatchString(svcRequiredStr(t, ricevuta, "bollettinoId")) {
		t.Fatalf("unexpected bollettinoId: %v", ricevuta["bollettinoId"])
	}
	dettaglio, ok := paid["dettaglio"].([]string)
	if !ok {
		t.Fatalf("expected []string dettaglio, got %T", paid["dettaglio"])
	}
	foundDettaglio := false
	for _, d := range dettaglio {
		if strings.Contains(d, "Tassa regionale") {
			foundDettaglio = true
		}
	}
	if !foundDettaglio {
		t.Fatalf("expected Tassa regionale in dettaglio: %v", dettaglio)
	}
}

func TestServizi(t *testing.T) {
	s := Servizi(svcFixture(t, "sStudentiAttivaServizi.real.html"), svcTestBase)
	servizi := svcSlice(t, s["servizi"])
	if len(servizi) != 3 {
		t.Fatalf("expected 3 servizi, got %d", len(servizi))
	}
	for _, item := range servizi {
		path := svcRequiredStr(t, item, "path")
		if !strings.HasPrefix(path, "/totem/") || !strings.HasSuffix(path, ".jsp") {
			t.Fatalf("unexpected path: %q", path)
		}
	}
	officeName := regexp.MustCompile(`(?i)Office365`)
	mathName := regexp.MustCompile(`(?i)Mathematica`)
	if svcContainsMatching(servizi, officeName, "nome") == nil {
		t.Fatal("expected Office365 service")
	}
	if svcContainsMatching(servizi, mathName, "nome") == nil {
		t.Fatal("expected Mathematica service")
	}
	office := svcContainsMatching(servizi, officeName, "nome")
	if !regexp.MustCompile(`(?i)^https?://`).MatchString(svcRequiredStr(t, office, "infoLink")) {
		t.Fatalf("unexpected office infoLink: %v", office["infoLink"])
	}

	active := Servizi(svcFixture(t, "sStudentiAttivaServizi.active.real.html"), svcTestBase)
	activeServizi := svcSlice(t, active["servizi"])
	if len(activeServizi) != 5 {
		t.Fatalf("expected 5 servizi, got %d", len(activeServizi))
	}
	activeOffice := svcContainsMatching(activeServizi, officeName, "nome")
	if activeOffice == nil {
		t.Fatal("expected Office365 service in active fixture")
	}
	if d := svcRequiredStr(t, activeOffice, "descrizione"); !strings.Contains(d, "e-mail") {
		t.Fatalf("unexpected office descrizione: %q", d)
	}
	if !regexp.MustCompile(`(?i)^https?://`).MatchString(svcRequiredStr(t, activeOffice, "infoLink")) {
		t.Fatalf("unexpected active office infoLink: %v", activeOffice["infoLink"])
	}

	matlab := svcContainsMatching(activeServizi, regexp.MustCompile(`(?i)MatLab`), "nome")
	if matlab == nil {
		t.Fatal("expected MatLab service in active fixture")
	}
	if matlab["descrizione"] != nil {
		t.Fatalf("expected nil MatLab descrizione, got %v", matlab["descrizione"])
	}
	if matlab["infoLink"] != nil {
		t.Fatalf("expected nil MatLab infoLink, got %v", matlab["infoLink"])
	}
	if !regexp.MustCompile(`OperazioneOK\.jsp`).MatchString(svcRequiredStr(t, matlab, "path")) {
		t.Fatalf("unexpected MatLab path: %v", matlab["path"])
	}
	codes := svcSlice(t, matlab["codes"])
	if len(codes) != 1 {
		t.Fatalf("expected 1 MatLab code, got %d", len(codes))
	}
	if codes[0]["label"] != nil {
		t.Fatalf("expected nil code label, got %v", codes[0]["label"])
	}
	if !regexp.MustCompile(`^[\d-]+$`).MatchString(svcRequiredStr(t, codes[0], "value")) {
		t.Fatalf("unexpected MatLab code: %v", codes[0]["value"])
	}
}

func TestCodesAndCode(t *testing.T) {
	matlabHTML := svcFixture(t, "attivazioneMatlab.real.html")
	matlab := Codes(matlabHTML)
	if len(matlab) != 1 {
		t.Fatalf("expected 1 MatLab code, got %d", len(matlab))
	}
	if matlab[0]["label"] != nil {
		t.Fatalf("expected nil label, got %v", matlab[0]["label"])
	}
	if !regexp.MustCompile(`^[\d-]+$`).MatchString(svcRequiredStr(t, matlab[0], "value")) {
		t.Fatalf("unexpected MatLab code: %v", matlab[0]["value"])
	}
	if code := Code(matlabHTML); code == nil || !regexp.MustCompile(`^[\d-]+$`).MatchString(svcStr(t, code)) {
		t.Fatalf("unexpected Code result: %v", code)
	}

	math := Codes(svcFixture(t, "attivazioneMathematica.real.html"))
	if len(math) != 1 {
		t.Fatalf("expected 1 Mathematica code, got %d", len(math))
	}
	if !strings.HasPrefix(svcRequiredStr(t, math[0], "value"), "https://user.wolfram.com/") {
		t.Fatalf("unexpected Mathematica code: %v", math[0]["value"])
	}

	ni := Codes(svcFixture(t, "attivazioneNationalInstruments.real.html"))
	if len(ni) != 2 {
		t.Fatalf("expected 2 National Instruments codes, got %d", len(ni))
	}
	for i := 0; i < 2; i++ {
		if !regexp.MustCompile(`^D11L\d+$`).MatchString(svcRequiredStr(t, ni[i], "value")) {
			t.Fatalf("unexpected NI value %d: %v", i, ni[i]["value"])
		}
	}
	if !regexp.MustCompile(`(?i)LabVIEW`).MatchString(svcRequiredStr(t, ni[0], "label")) {
		t.Fatalf("unexpected first NI label: %v", ni[0]["label"])
	}
	if !regexp.MustCompile(`(?i)Multisim`).MatchString(svcRequiredStr(t, ni[1], "label")) {
		t.Fatalf("unexpected second NI label: %v", ni[1]["label"])
	}
}

func TestAzioneAndGeneratedCode(t *testing.T) {
	page := svcFixture(t, "mycampusAttivazione.real.html")
	if codes := Codes(page); len(codes) != 0 {
		t.Fatalf("expected no static codes, got %v", codes)
	}
	if code := Code(page); code != nil {
		t.Fatalf("expected nil Code on flow page, got %v", code)
	}
	az := Azione(page, svcTestBase)
	if az == nil {
		t.Fatal("expected Azione")
	}
	azMap := svcMap(t, az)
	if !regexp.MustCompile(`(?i)genera`).MatchString(svcRequiredStr(t, azMap, "label")) {
		t.Fatalf("unexpected Azione label: %v", azMap["label"])
	}
	if got := svcRequiredStr(t, azMap, "path"); got != "/totem/jsp/myCampus/richiestaAttivazione.jsp?Genera=si" {
		t.Fatalf("unexpected Azione path: %q", got)
	}

	generated := GeneratedCode(svcFixture(t, "mycampusGenera.real.html"))
	if generated == nil {
		t.Fatal("expected generated code")
	}
	if !regexp.MustCompile(`^[A-Z0-9]+$`).MatchString(svcStr(t, generated)) {
		t.Fatalf("unexpected generated code: %v", generated)
	}
}

func TestCertificati(t *testing.T) {
	c := Certificati(svcFixture(t, "preIndexCertificati.real.html"))
	studente := svcMap(t, c["studente"])
	if !regexp.MustCompile(`^\d{7}$`).MatchString(svcRequiredStr(t, studente, "matricola")) {
		t.Fatalf("unexpected matricola: %v", studente["matricola"])
	}
	certs := svcSlice(t, c["certificati"])
	if len(certs) != 3 {
		t.Fatalf("expected 3 certificati, got %d", len(certs))
	}
	storico := svcContainsMatching(certs, regexp.MustCompile(`(?i)storico`), "nome")
	if storico == nil {
		t.Fatal("expected storico certificate")
	}
	parametri, ok := storico["parametri"].(map[string]string)
	if !ok || parametri["tipo"] != "2" {
		t.Fatalf("unexpected storico parametri: %v", storico["parametri"])
	}
	if note := svcRequiredStr(t, c, "limiteNote"); !regexp.MustCompile(`(?i)Attenzione`).MatchString(note) {
		t.Fatalf("unexpected limiteNote: %q", note)
	}

	active := Certificati(svcFixture(t, "preIndexCertificati.active.real.html"))
	activeStudente := svcMap(t, active["studente"])
	if !regexp.MustCompile(`^\d{7}$`).MatchString(svcRequiredStr(t, activeStudente, "matricola")) {
		t.Fatalf("unexpected active matricola: %v", activeStudente["matricola"])
	}
	activeCerts := svcSlice(t, active["certificati"])
	if len(activeCerts) != 1 {
		t.Fatalf("expected 1 active certificate, got %d", len(activeCerts))
	}
	if got := svcRequiredStr(t, activeCerts[0], "path"); got != "certificatoIscrizione.jsp" {
		t.Fatalf("unexpected active cert path: %q", got)
	}
	activeParametri, ok := activeCerts[0]["parametri"].(map[string]string)
	if !ok || activeParametri["tipo"] != "1" {
		t.Fatalf("unexpected active cert parametri: %v", activeCerts[0]["parametri"])
	}
}

func TestIsee(t *testing.T) {
	i := Isee(svcFixture(t, "autorizzazioneIsee.real.html"))
	autorizzazioni := svcSlice(t, i["autorizzazioni"])
	if len(autorizzazioni) != 1 {
		t.Fatalf("expected 1 autorizzazione, got %d", len(autorizzazioni))
	}
	row := autorizzazioni[0]
	if row["annoAccademico"] != "2026/2027" {
		t.Fatalf("unexpected annoAccademico: %v", row["annoAccademico"])
	}
	if row["erroreInps"] != nil {
		t.Fatalf("expected nil erroreInps, got %v", row["erroreInps"])
	}
	if row["protocollo"] != "INPS-ISEE-2026-00000000X-00" {
		t.Fatalf("unexpected protocollo: %v", row["protocollo"])
	}
	if !regexp.MustCompile(`(?i)tasse calcolate`).MatchString(svcRequiredStr(t, row, "stato")) {
		t.Fatalf("unexpected stato: %v", row["stato"])
	}
}
