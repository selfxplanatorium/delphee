package insights

import (
	"reflect"
	"testing"
)

func sessioneEsame(codice string, cfu int) M {
	return pianoEsameTest(M{"codice": codice, "nome": codice, "cfu": cfu, "annoCorso": "1", "taf": "B", "gruppo": nil})
}

func pianoSessione(mancanti ...M) M {
	return M{"esami": mancanti}
}

func prenotazioniSessione(items ...M) M {
	return M{"prenotazioni": items}
}

func TestSessionPlanner(t *testing.T) {
	oggi := "2026-12-10"

	t.Run("spreads exams apart, fewer sittings first", func(t *testing.T) {
		r := Sessione(
			pianoSessione(sessioneEsame("A", 12), sessioneEsame("B", 6)),
			prenotazioniSessione(),
			[]M{
				appelloTest("A", "2027-01-10", nil),
				appelloTest("A", "2027-01-20", nil),
				appelloTest("B", "2027-01-12", nil),
			},
			nil,
			oggi,
		)
		got := make([][]any, 0)
		for _, p := range listOf(t, r["pianificati"]) {
			got = append(got, []any{getStr(p, "codice"), getStr(mapField(p, "appello"), "dataEsame"), p["ravvicinato"]})
		}
		want := [][]any{
			{"B", "2027-01-12", false},
			{"A", "2027-01-20", false},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("pianificati = %#v, want %#v", got, want)
		}
		pian := listOf(t, r["pianificati"])
		alts := make([]any, 0)
		for _, x := range listOf(t, pian[1]["alternative"]) {
			alts = append(alts, x["dataEsame"])
		}
		if !reflect.DeepEqual(alts, []any{"2027-01-10"}) {
			t.Fatalf("alternative = %#v", alts)
		}
	})

	t.Run("marks forced close pair and reports no sitting", func(t *testing.T) {
		r := Sessione(
			pianoSessione(sessioneEsame("A", 12), sessioneEsame("B", 12), sessioneEsame("C", 6)),
			prenotazioniSessione(),
			[]M{
				appelloTest("A", "2027-01-10", nil),
				appelloTest("B", "2027-01-11", nil),
			},
			nil,
			oggi,
		)
		vicine := 0
		for _, p := range listOf(t, r["pianificati"]) {
			if p["ravvicinato"] == true {
				vicine++
			}
		}
		if vicine != 1 {
			t.Fatalf("ravvicinati = %d", vicine)
		}
		codici := make([]string, 0)
		for _, x := range listOf(t, r["senzaAppello"]) {
			codici = append(codici, getStr(x, "codice"))
		}
		if !reflect.DeepEqual(codici, []string{"C"}) {
			t.Fatalf("senzaAppello = %v", codici)
		}
	})

	t.Run("keeps booked fixed, skips closed windows and excluded", func(t *testing.T) {
		r := Sessione(
			pianoSessione(sessioneEsame("A", 12), sessioneEsame("B", 6), sessioneEsame("C", 6)),
			prenotazioniSessione(M{"codice": "A", "dataEsame": "2027-01-10"}),
			[]M{
				appelloTest("A", "2027-01-10", M{"finePrenotazione": "2026-12-05"}),
				appelloTest("A", "2027-01-30", nil),
				appelloTest("B", "2027-01-11", M{"finePrenotazione": "2026-12-01"}),
				appelloTest("B", "2027-02-01", nil),
				appelloTest("C", "2027-01-15", nil),
			},
			map[string]bool{"C": true},
			oggi,
		)
		got := make([][]any, 0)
		for _, p := range listOf(t, r["pianificati"]) {
			got = append(got, []any{
				getStr(p, "codice"),
				getStr(mapField(p, "appello"), "dataEsame"),
				p["prenotato"],
				p["prenotazione"],
			})
		}
		want := [][]any{
			{"A", "2027-01-10", true, "chiusa"},
			{"B", "2027-02-01", false, "aperta"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("pianificati = %#v, want %#v", got, want)
		}
	})
}
