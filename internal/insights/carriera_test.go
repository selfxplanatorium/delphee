package insights

import (
	"reflect"
	"testing"
)

func carrieraInsightsFixture() insightsInput {
	carriera := M{
		"header": M{"studente": nil, "matricola": "1", "cdl": nil},
		"rendimento": M{
			"esamiValidi": nil, "cfuEsamiValidi": nil, "idoneita": nil,
			"cfuIdoneita": nil, "mediaAritmetica": nil, "mediaPonderata": nil,
		},
		"esami": []M{
			esameTest(M{"codice": "A", "nome": "ANALISI", "data": "2025-02-10", "cfu": 12, "voto": votoTest(24, false), "votoLabel": "24", "verbale": "V1"}),
			esameTest(M{"codice": "B", "nome": "FISICA", "data": "2025-07-01", "cfu": 6, "voto": votoTest(30, true), "votoLabel": "30L", "verbale": "V2"}),
			esameTest(M{"codice": "C", "nome": "INGLESE", "data": "2025-06-01", "stato": "non_superato", "verbale": "V3"}),
			esameTest(M{"codice": "C", "nome": "INGLESE", "data": "2025-09-20", "voto": votoTest(27, false), "votoLabel": "27", "verbale": "V4"}),
			esameTest(M{"codice": "P", "nome": "SCRITTO", "data": "2025-05-01", "cfu": nil, "voto": M{"tipo": "qualifica", "valore": "OTTIMO"}, "isPartial": true}),
		},
	}
	piano := M{
		"cdl": nil, "annoCorso": nil, "composerUrl": nil, "esamiDa": nil,
		"piani": []M{
			{"ps": nil, "aa": "2025/2026", "ultimaModifica": "01/10/2025 10:00:00", "denominazione": nil, "status": "Approvato", "composerUrl": nil},
		},
		"esami": []M{
			pianoEsameTest(M{"codice": "A", "nome": "ANALISI", "stato": "superato", "taf": "A"}),
			pianoEsameTest(M{"codice": "B", "nome": "FISICA", "cfu": 6, "stato": "superato"}),
			pianoEsameTest(M{"codice": "C", "nome": "INGLESE", "stato": "superato"}),
			pianoEsameTest(M{"codice": "D", "nome": "STORIA", "cfu": 6, "annoCorso": "2", "gruppo": "QUADRO 1 Un esame a scelta tra:"}),
			pianoEsameTest(M{"codice": "E", "nome": "INFORMATICA", "annoCorso": "3"}),
			pianoEsameTest(M{"codice": "F", "nome": "PROVA FINALE", "cfu": 6, "annoCorso": "3", "taf": "E", "gruppo": "Per la prova finale"}),
		},
	}
	prenotazioni := M{
		"prenotazioni": []M{
			prenotazioneTest(M{"codice": "C", "insegnamento": "INGLESE (UNICO)", "dataEsame": "2025-05-15"}),
			prenotazioneTest(M{"codice": "C", "insegnamento": "INGLESE (UNICO)", "dataEsame": "2025-06-01", "verbale": "V3"}),
			prenotazioneTest(M{"codice": "C", "insegnamento": "INGLESE (UNICO)", "dataEsame": "2025-09-20", "verbale": "V4"}),
			prenotazioneTest(M{"codice": "E", "insegnamento": "INFORMATICA (UNICO)", "dataEsame": "2025-11-20"}),
		},
	}
	return insightsInput{
		carriera:     carriera,
		piano:        piano,
		prenotazioni: prenotazioni,
		anagrafica:   M{"aaImmatricolazione": "2024/2025", "tipologiaCorso": "Laurea"},
		oggi:         "2025-10-01",
	}
}

func TestAAOfStartsAcademicYearOnFirstNovember(t *testing.T) {
	if got := AAOf("2025-10-31"); got != "2024/2025" {
		t.Fatalf("got %q", got)
	}
	if got := AAOf("2025-11-01"); got != "2025/2026" {
		t.Fatalf("got %q", got)
	}
}

func TestCareerInsights(t *testing.T) {
	ins := buildInsights(carrieraInsightsFixture())

	t.Run("weighted average", func(t *testing.T) {
		media := objectOf(t, ins["media"])
		if got := numOf(t, media["ponderata"]); got != 26.4 {
			t.Fatalf("ponderata = %v", got)
		}
		if got := numOf(t, media["baseLaurea"]); got != 96.8 {
			t.Fatalf("baseLaurea = %v", got)
		}
		found30L := false
		for _, d := range listOf(t, media["distribuzione"]) {
			if d["voto"] == "30L" {
				found30L = true
				if numOf(t, d["esami"]) != 1 {
					t.Fatalf("30L count = %v", d["esami"])
				}
			}
		}
		if !found30L {
			t.Fatal("missing 30L distribution row")
		}
		got := make([]float64, 0)
		for _, p := range listOf(t, media["andamento"]) {
			got = append(got, numOf(t, p["mediaCumulata"]))
		}
		want := []float64{24, 26, 26.4}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("andamento = %v, want %v", got, want)
		}
	})

	t.Run("progress against the plan", func(t *testing.T) {
		prog := objectOf(t, ins["progresso"])
		if numOf(t, prog["cfuAcquisiti"]) != 30 ||
			numOf(t, prog["cfuTotali"]) != 54 ||
			prog["totaliDaPiano"] != true ||
			numOf(t, prog["cfuMancanti"]) != 24 {
			t.Fatalf("progresso = %#v", prog)
		}
		codici := make([]string, 0)
		for _, e := range listOf(t, prog["esamiMancanti"]) {
			codici = append(codici, getStr(e, "codice"))
		}
		want := []string{"D", "E", "F"}
		if !reflect.DeepEqual(codici, want) {
			t.Fatalf("esamiMancanti = %v, want %v", codici, want)
		}
	})

	t.Run("graduation forecast from recent pace", func(t *testing.T) {
		p := objectOf(t, ins["previsione"])
		checks := map[string]any{
			"durataAnni":      float64(3),
			"ultimoAaInCorso": "2026/2027",
			"scadenzaInCorso": "2028-03-31",
			"ritmoRecente":    float64(30),
			"ritmoUsato":      float64(30),
		}
		for k, want := range checks {
			if p[k] != want {
				t.Fatalf("%s = %#v, want %#v", k, p[k], want)
			}
		}
		if p["inCorso"] != true {
			t.Fatalf("inCorso = %#v", p["inCorso"])
		}
		cum := listOf(t, p["cfuCumulati"])
		last := cum[len(cum)-1]
		if last["data"] != "2025-09-20" || numOf(t, last["cfu"]) != 30 {
			t.Fatalf("last cfuCumulati = %#v", last)
		}
	})

	t.Run("target solver excludes pass/fail activities", func(t *testing.T) {
		ob := objectOf(t, ins["obiettivo"])
		if numOf(t, ob["cfuDaValutare"]) != 18 {
			t.Fatalf("cfuDaValutare = %v", ob["cfuDaValutare"])
		}
		codici := make([]string, 0)
		for _, e := range listOf(t, ob["esami"]) {
			codici = append(codici, getStr(e, "codice"))
		}
		want := []string{"E", "D"}
		if !reflect.DeepEqual(codici, want) {
			t.Fatalf("obiettivo exams = %v, want %v", codici, want)
		}
	})

	t.Run("bookings linked through record number", func(t *testing.T) {
		var inglese M
		for _, s := range listOf(t, ins["tentativi"]) {
			if s["codice"] == "C" {
				inglese = s
			}
		}
		if inglese == nil {
			t.Fatal("missing C story")
		}
		esiti := make([]string, 0)
		for _, tt := range listOf(t, inglese["tentativi"]) {
			esiti = append(esiti, getStr(tt, "esito"))
		}
		want := []string{"senza_esito", "non_superato", "superato"}
		if !reflect.DeepEqual(esiti, want) {
			t.Fatalf("esiti = %v, want %v", esiti, want)
		}
		if numOf(t, inglese["superatoAl"]) != 3 {
			t.Fatalf("superatoAl = %v", inglese["superatoAl"])
		}
		var eStory M
		for _, s := range listOf(t, ins["tentativi"]) {
			if s["codice"] == "E" {
				eStory = s
			}
		}
		if got := listOf(t, eStory["tentativi"])[0]["esito"]; got != "in_programma" {
			t.Fatalf("E esito = %v", got)
		}
	})

	t.Run("timeline and checklist", func(t *testing.T) {
		timeline := listOf(t, ins["timeline"])
		if timeline[0]["tipo"] != "immatricolazione" {
			t.Fatalf("first timeline event = %#v", timeline[0])
		}
		assenze := 0
		for _, e := range timeline {
			if e["tipo"] == "assenza" {
				assenze++
			}
		}
		if assenze != 1 {
			t.Fatalf("assenze = %d", assenze)
		}
		voci := make(map[string]string)
		for _, c := range listOf(t, ins["checklist"]) {
			voci[getStr(c, "voce")] = getStr(c, "stato")
		}
		for k, want := range map[string]string{"Esami del piano": "da_fare", "Prova finale": "da_fare", "Piano di studi": "ok"} {
			if voci[k] != want {
				t.Fatalf("checklist[%s] = %q, want %q", k, voci[k], want)
			}
		}
	})

	t.Run("elective groups only", func(t *testing.T) {
		gruppi := listOf(t, ins["gruppiScelta"])
		if len(gruppi) != 1 || gruppi[0]["gruppo"] != "QUADRO 1 Un esame a scelta tra:" {
			t.Fatalf("gruppiScelta = %#v", gruppi)
		}
	})
}

func TestChangesAndExtrasInFullInsights(t *testing.T) {
	in := carrieraInsightsFixture()
	in.tasse = M{
		"studente": M{"matricola": "1"}, "iscrizione": M{"anno": "2025/2026"},
		"anni": []M{
			{
				"anno": "2025/2026", "isee": nil,
				"rate": []M{
					{
						"numero": "1", "importo": 200, "saldato": false, "bollettini": []M{},
					},
					{
						"numero": "2", "importo": 100, "saldato": true,
						"bollettini": []M{{"dataPagamento": "2025-03-01", "importo": 100}},
					},
				},
			},
		},
	}
	in.isee = M{
		"autorizzazioni": []M{{"annoAccademico": "2025/2026", "stato": nil, "autorizzazione": "INPS"}},
	}
	ins := buildInsights(in)
	timeline := listOf(t, ins["timeline"])
	var tassa M
	for _, e := range timeline {
		if e["tipo"] == "tassa" {
			tassa = e
		}
	}
	if tassa == nil {
		t.Fatal("missing tassa timeline event")
	}
	if tassa["titolo"] != "Rata 2 pagata" || tassa["dettaglio"] != "100.00 € · AA 2025/2026" {
		t.Fatalf("tassa event = %#v", tassa)
	}
	voci := make(map[string]M)
	for _, c := range listOf(t, ins["checklist"]) {
		voci[getStr(c, "voce")] = c
	}
	if voci["Tasse"]["stato"] != "attenzione" {
		t.Fatalf("Tasse checklist = %#v", voci["Tasse"])
	}
	if voci["ISEE-U"]["stato"] != "ok" || voci["ISEE-U"]["dettaglio"] != "2025/2026: INPS" {
		t.Fatalf("ISEE-U checklist = %#v", voci["ISEE-U"])
	}
}

func TestBuildAndTentativiPublicShapes(t *testing.T) {
	in := carrieraInsightsFixture()
	got := BuildFull(in.carriera, in.prenotazioni, in.piano, nil, nil, nil, in.oggi)
	for _, key := range []string{"oggi", "progresso", "media", "perAnno", "previsione", "obiettivo", "tentativi", "timeline", "checklist", "gruppiScelta"} {
		if _, ok := got[key]; !ok {
			t.Fatalf("Build missing key %q", key)
		}
	}
	if got["oggi"] != in.oggi {
		t.Fatalf("oggi = %#v", got["oggi"])
	}
	previsione := objectOf(t, got["previsione"])
	if previsione["ritmoRecente"] != float64(30) {
		t.Fatalf("ritmoRecente = %#v", previsione["ritmoRecente"])
	}
	if previsione["aaImmatricolazione"] != nil || previsione["inCorso"] != nil {
		t.Fatalf("missing anagrafica should degrade: %#v", previsione)
	}

	story := Tentativi("C", in.carriera, in.prenotazioni, in.oggi)
	storia := objectOf(t, story)
	if storia["codice"] != "C" || numOf(t, storia["superatoAl"]) != 3 {
		t.Fatalf("Tentativi(C) = %#v", storia)
	}
	if Tentativi("MISSING", in.carriera, in.prenotazioni, in.oggi) != nil {
		t.Fatal("Tentativi(missing) should be nil")
	}
}
