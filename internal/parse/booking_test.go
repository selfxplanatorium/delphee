package parse

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readBookingFixture(t *testing.T, name string) string {
	t.Helper()
	paths := []string{
		filepath.Join("..", "..", "tests", "fixtures", name),
		filepath.Join("tests", "fixtures", name),
	}
	var b []byte
	var err error
	for _, p := range paths {
		b, err = os.ReadFile(p)
		if err == nil {
			break
		}
	}
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	runes := make([]rune, len(b))
	for i, c := range b {
		runes[i] = rune(c)
	}
	return string(runes)
}

func checkBookingString(t *testing.T, m M, key, want string) {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	got, ok := v.(string)
	if !ok {
		t.Fatalf("key %q: want string, got %T (%v)", key, v, v)
	}
	if got != want {
		t.Fatalf("key %q: got %q, want %q", key, got, want)
	}
}

func bookingString(t *testing.T, m M, key string) string {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	got, ok := v.(string)
	if !ok {
		t.Fatalf("key %q: want string, got %T (%v)", key, v, v)
	}
	return got
}

func checkBookingNumber(t *testing.T, m M, key string, want float64) {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	var got float64
	switch n := v.(type) {
	case int:
		got = float64(n)
	case int8:
		got = float64(n)
	case int16:
		got = float64(n)
	case int32:
		got = float64(n)
	case int64:
		got = float64(n)
	case uint:
		got = float64(n)
	case uint8:
		got = float64(n)
	case uint16:
		got = float64(n)
	case uint32:
		got = float64(n)
	case uint64:
		got = float64(n)
	case float32:
		got = float64(n)
	case float64:
		got = n
	default:
		t.Fatalf("key %q: want number, got %T (%v)", key, v, v)
	}
	if got != want {
		t.Fatalf("key %q: got %v, want %v", key, got, want)
	}
}

func checkBookingNil(t *testing.T, m M, key string) {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	if v != nil {
		t.Fatalf("key %q: want nil, got %T (%v)", key, v, v)
	}
}

func bookingSlice(t *testing.T, m M, key string) []M {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	got, ok := v.([]M)
	if !ok {
		t.Fatalf("key %q: want []M, got %T", key, v)
	}
	return got
}

func bookingBool(t *testing.T, m M, key string) bool {
	t.Helper()
	v, ok := m[key]
	if !ok {
		t.Fatalf("missing key %q", key)
	}
	got, ok := v.(bool)
	if !ok {
		t.Fatalf("key %q: want bool, got %T", key, v)
	}
	return got
}

func TestAppelli(t *testing.T) {
	html := `<html><body><table>
<tr>
  <th>Codice</th><th>Insegnamento</th><th>Data</th>
  <th>Posti disponibili</th><th>Iscritti</th><th>Stato</th>
</tr>
<tr>
  <td>ABC</td><td>ANALISI I</td><td>15/01/2027</td>
  <td>12</td><td>3</td><td>Aperto</td>
</tr>
<tr>
  <td></td><td>FISICA I</td><td>20/02/2027</td>
  <td>0</td><td>0</td><td></td>
</tr>
<tr>
  <td>CH3</td><td>CHIMICA</td><td>--</td>
  <td>--</td><td>--</td><td>Chiuso</td>
</tr>
</table></body></html>`

	rows := Appelli(html)
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(rows))
	}
	first := rows[0]
	checkBookingString(t, first, "codice", "ABC")
	checkBookingString(t, first, "insegnamento", "ANALISI I")
	checkBookingString(t, first, "data", "2027-01-15")
	checkBookingNumber(t, first, "postiDisponibili", 12)
	checkBookingNil(t, first, "postiTotali")
	checkBookingNumber(t, first, "iscritti", 3)
	checkBookingString(t, first, "stato", "aperto")

	second := rows[1]
	checkBookingNil(t, second, "codice")
	checkBookingString(t, second, "stato", "pieno")

	third := rows[2]
	checkBookingNil(t, third, "data")
	checkBookingNil(t, third, "postiDisponibili")
	checkBookingNil(t, third, "iscritti")
	checkBookingString(t, third, "stato", "chiuso")

	empty := Appelli("<html><body><table><tr><td>foo</td></tr></table></body></html>")
	if empty == nil || len(empty) != 0 {
		t.Fatalf("want empty non-nil slice, got %#v", empty)
	}
}

func TestCalendario(t *testing.T) {
	rows := Calendario(readBookingFixture(t, "calendarioEsami.real.html"))
	if len(rows) <= 200 {
		t.Fatalf("got %d rows, want > 200", len(rows))
	}
	gruppi := map[string]bool{}
	for _, r := range rows {
		if bookingString(t, r, "insegnamento") == "" {
			t.Fatalf("empty insegnamento: %#v", r)
		}
		gruppi[bookingString(t, r, "idCorIns")] = true
	}
	if len(gruppi) != 30 {
		t.Fatalf("got %d groups, want 30", len(gruppi))
	}

	first := rows[0]
	for _, key := range []string{"dataEsame", "inizioPrenotazione", "finePrenotazione"} {
		v := bookingString(t, first, key)
		if len(v) != 10 || v[4] != '-' || v[7] != '-' {
			t.Fatalf("%s: got %q, want ISO date", key, v)
		}
	}
	codice := bookingString(t, first, "codice")
	if codice == "" || strings.Trim(codice, "0123456789") != "" {
		t.Fatalf("codice: got %q, want digits", codice)
	}
	ora := bookingString(t, first, "ora")
	if len(ora) != 5 || ora[2] != ':' {
		t.Fatalf("ora: got %q, want HH:MM", ora)
	}
	stato := bookingString(t, first, "stato")
	if stato != "aperto" && stato != "chiuso" && stato != "sconosciuto" {
		t.Fatalf("unexpected stato %q", stato)
	}
	foundOpen := false
	for _, r := range rows {
		if bookingString(t, r, "stato") == "aperto" {
			foundOpen = true
			break
		}
	}
	if !foundOpen {
		t.Fatal("expected at least one open appello")
	}

	empty := Calendario("<html><body><table><tr><td>foo</td></tr></table></body></html>")
	if empty == nil || len(empty) != 0 {
		t.Fatalf("want empty non-nil slice, got %#v", empty)
	}
}

func TestPrenotazioni(t *testing.T) {
	p := Prenotazioni(readBookingFixture(t, "visualizzaPrenotazioni.real.html"))
	rows := bookingSlice(t, p, "prenotazioni")
	if len(rows) != 11 {
		t.Fatalf("got %d bookings, want 11", len(rows))
	}
	first := rows[0]
	checkBookingString(t, first, "insegnamento", "LINGUA POLACCA 2 (UNICO)")
	checkBookingNumber(t, first, "cfu", 12)
	checkBookingString(t, first, "annoAccademico", "2025/2026")
	checkBookingString(t, first, "dataEsame", "2026-06-17")
	checkBookingString(t, first, "finePrenotazione", "2026-06-14")
	checkBookingNumber(t, first, "posizione", 2)
	checkBookingNumber(t, first, "prenotati", 2)
	if bookingBool(t, first, "attiva") {
		t.Fatal("first booking should not be active")
	}
	verbale := bookingString(t, first, "verbale")
	if !strings.HasPrefix(verbale, "LETT-") {
		t.Fatalf("verbale: got %q", verbale)
	}
	ref, ok := first["ref"].(M)
	if !ok {
		t.Fatalf("ref: want M, got %T", first["ref"])
	}
	checkBookingString(t, ref, "id", "4824144")
	checkBookingString(t, ref, "index", "0")
	checkBookingString(t, ref, "ordine", "2")

	foundNilVerbale := false
	for _, r := range rows {
		if v, ok := r["verbale"]; ok && v == nil {
			foundNilVerbale = true
			break
		}
	}
	if !foundNilVerbale {
		t.Fatal("expected a booking with null verbale")
	}

	empty := Prenotazioni(readBookingFixture(t, "visualizzaPrenotazioni.empty.real.html"))
	emptyRows := bookingSlice(t, empty, "prenotazioni")
	if emptyRows == nil || len(emptyRows) != 0 {
		t.Fatalf("want empty non-nil slice, got %#v", emptyRows)
	}
}

func TestPrenotazioneDettaglio(t *testing.T) {
	d := Dettaglio(readBookingFixture(t, "dettagliPrenotazione.real.html"))
	checkBookingString(t, d, "insegnamento", "LINGUA POLACCA 2 (UNICO)")
	checkBookingString(t, d, "dataEsame", "2026-06-17")
	checkBookingString(t, d, "orario", "11:00")
	checkBookingString(t, d, "modalita", "ORALE")
	checkBookingString(t, d, "sessione", "ESTIVA")
	checkBookingString(t, d, "edificio", "B")
	checkBookingString(t, d, "aula", "STUDIO 38")
	checkBookingNil(t, d, "comunicazioni")

	moduli := bookingSlice(t, d, "moduli")
	if len(moduli) != 2 {
		t.Fatalf("got %d moduli, want 2", len(moduli))
	}
	checkBookingString(t, moduli[0], "ssd", "L-LIN/21")
	checkBookingNumber(t, moduli[0], "cfu", 6)
}

func TestCorsi(t *testing.T) {
	c := Corsi(readBookingFixture(t, "visualizzaIscrivibili.real.html"))
	corsi := bookingSlice(t, c, "corsi")
	if len(corsi) != 18 {
		t.Fatalf("got %d corsi, want 18", len(corsi))
	}
	first := corsi[0]
	checkBookingString(t, first, "codice", "804001392")
	checkBookingString(t, first, "nome", "ABILITA' INFORMATICHE E TELEMATICHE")
	checkBookingString(t, first, "annoAccademico", "2025/2026")
	checkBookingNumber(t, first, "cfu", 2)
	checkBookingString(t, first, "docente", "BARANIELLO VINCENZO")
	checkBookingString(t, first, "sessione", "UNICO")
	checkBookingString(t, first, "classeVirtuale", "Attivata")
	checkBookingString(t, first, "id", "12719")
	checkBookingString(t, corsi[3], "nome", "LETTERATURA INGLESE 1")
}

func TestInfoInsegnamento(t *testing.T) {
	i := Info(readBookingFixture(t, "infoEsame.real.html"))
	obiettivi := bookingString(t, i, "obiettivi")
	if !strings.HasPrefix(obiettivi, "OBIETTIVI FORMATIVI") {
		t.Fatalf("obiettivi: got %q", obiettivi)
	}
	checkBookingString(t, i, "prerequisiti", "Buona conoscenza della Lingua italiana.\nConoscenza di base della Letteratura italiana.")
	checkBookingString(t, i, "metodiInsegnamento", "FRONTALE")
	checkBookingString(t, i, "metodiValutazione", "ORALE")
	programma := bookingString(t, i, "programma")
	if !strings.Contains(programma, "valido per 12 cfu per i corsi di laurea in:") {
		t.Fatalf("programma missing expected text: %q", programma)
	}
	moduli := bookingSlice(t, i, "moduli")
	if moduli == nil || len(moduli) != 0 {
		t.Fatalf("want empty non-nil moduli, got %#v", moduli)
	}

	withModuli := Info(readBookingFixture(t, "infoEsame.moduli.real.html"))
	checkBookingNil(t, withModuli, "obiettivi")
	checkBookingNil(t, withModuli, "programma")
	mods := bookingSlice(t, withModuli, "moduli")
	if len(mods) != 2 {
		t.Fatalf("got %d moduli, want 2", len(mods))
	}
	checkBookingString(t, mods[0], "nome", "LETTERATURA ANGLO-AMERICANA 1 A")
	checkBookingNumber(t, mods[0], "cfu", 6)
	checkBookingString(t, mods[0], "ssd", "L-LIN/11")
	checkBookingString(t, mods[0], "docente", "MARINO ELISABETTA")
	checkBookingNil(t, mods[0], "programma")
}
