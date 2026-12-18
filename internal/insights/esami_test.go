package insights

import (
	"net/url"
	"reflect"
	"testing"
)

func esamiSearchFixture() M {
	return M{
		"esami": []M{
			esameTest(M{
				"codice": "A", "nome": "ANALISI MATEMATICA", "ssd": "MAT/05",
				"annoAccademico": "2024/2025", "data": "2025-02-10", "cfu": 12,
				"voto": votoTest(24, false), "votoLabel": "24/30", "stato": "superato",
			}),
			esameTest(M{
				"codice": "I", "nome": "IDONEITA INGLESE", "ssd": "L-LIN/12",
				"annoAccademico": "2023/2024", "data": "2024-06-01", "cfu": 3,
				"voto": M{"tipo": "qualifica", "valore": "IDONEO"}, "votoLabel": "IDONEO",
				"stato": "idoneo",
			}),
			esameTest(M{
				"codice": "F", "nome": "FISICA", "ssd": "FIS/01",
				"annoAccademico": "2024/2025", "data": "2025-07-01", "cfu": 6,
				"voto": votoTest(30, false), "votoLabel": "30/30", "stato": "in_corso",
			}),
			esameTest(M{
				"codice": "P", "nome": "SCRITTO", "ssd": nil,
				"annoAccademico": nil, "data": "2025-05-01", "cfu": nil,
				"voto": M{"tipo": "qualifica", "valore": "OTTIMO"}, "isPartial": true,
				"stato": "superato",
			}),
		},
	}
}

func TestEsamiSearch(t *testing.T) {
	c := esamiSearchFixture()

	t.Run("filters by stato", func(t *testing.T) {
		r := Esami(c, url.Values{"stato": {"idoneo"}})
		esami := listOf(t, r["esami"])
		if len(esami) != 1 || esami[0]["stato"] != "idoneo" {
			t.Fatalf("filtered = %#v", esami)
		}
	})

	t.Run("summarizes", func(t *testing.T) {
		r := Esami(c, url.Values{})
		s := objectOf(t, r["summary"])
		if numOf(t, s["totale"]) != float64(len(listOf(t, c["esami"]))) {
			t.Fatalf("totale = %v", s["totale"])
		}
		if numOf(t, s["superati"])+numOf(t, s["idonei"]) <= 0 {
			t.Fatalf("summary = %#v", s)
		}
		if numOf(t, s["cfuMedia"]) <= 0 {
			t.Fatalf("cfuMedia = %v", s["cfuMedia"])
		}
	})

	t.Run("route query filters", func(t *testing.T) {
		r := Esami(c, url.Values{
			"nome":    {"fisica"},
			"ssd":     {"fis/"},
			"aa":      {"2024/2025"},
			"stato":   {"in_corso, superato"},
			"partial": {"false"},
			"cfuMin":  {"5"},
			"cfuMax":  {"6"},
		})
		esami := listOf(t, r["esami"])
		if len(esami) != 1 || esami[0]["codice"] != "F" {
			t.Fatalf("filtered = %#v", esami)
		}

		// Invalid stato values collapse to no stato filter, as in routes.ts.
		r = Esami(c, url.Values{"stato": {"bogus"}})
		if len(listOf(t, r["esami"])) != 4 {
			t.Fatalf("invalid stato should not filter")
		}

		r = Esami(c, url.Values{"partial": {"true"}})
		esami = listOf(t, r["esami"])
		if len(esami) != 1 || esami[0]["codice"] != "P" {
			t.Fatalf("partial filter = %#v", esami)
		}
		// cfuMin/cfuMax exclude null CFU entries.
		r = Esami(c, url.Values{"cfuMin": {"1"}})
		for _, e := range listOf(t, r["esami"]) {
			if e["cfu"] == nil {
				t.Fatalf("null cfu passed cfuMin: %#v", e)
			}
		}
	})

	t.Run("summary fields", func(t *testing.T) {
		r := Esami(c, url.Values{})
		s := objectOf(t, r["summary"])
		checks := map[string]float64{
			"totale": 4, "superati": 2, "inCorso": 1, "nonSuperati": 0, "idonei": 1,
			"cfuTotali": 21, "cfuSuperati": 15,
		}
		for k, want := range checks {
			if got := numOf(t, s[k]); got != want {
				t.Fatalf("%s = %v, want %v", k, got, want)
			}
		}
		// (24 + 30) / 2 = 27
		if got := numOf(t, s["cfuMedia"]); got != 27 {
			t.Fatalf("cfuMedia = %v", got)
		}
		if got, want := s["anniAccademici"], []string{"2023/2024", "2024/2025"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("anniAccademici = %#v, want %#v", got, want)
		}
	})
}
