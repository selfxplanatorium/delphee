package insights

import "testing"

func esameTest(o M) M {
	e := M{
		"numero": nil, "ssd": nil, "annoAccademico": nil, "data": nil,
		"cfu": 12, "voto": nil, "votoLabel": nil, "note": nil,
		"tipoAttivita": nil, "verbale": nil, "stato": "superato", "isPartial": false,
	}
	for k, v := range o {
		e[k] = v
	}
	return e
}

func votoTest(valore any, lode bool) M {
	return M{"tipo": "trentesimi", "valore": valore, "lode": lode}
}

func pianoEsameTest(o M) M {
	e := M{
		"cfu": 12, "annoCorso": "1", "stato": "da_fare", "ssd": nil,
		"taf": "B", "gruppo": "Insegnamenti obbligatori",
	}
	for k, v := range o {
		e[k] = v
	}
	return e
}

func prenotazioneTest(o M) M {
	p := M{
		"insegnamento": "X (UNICO)", "cfu": 12, "codice": nil, "docente": nil,
		"annoAccademico": nil, "tipologia": nil, "finePrenotazione": nil,
		"dataEsame": nil, "appello": nil, "posizione": nil, "prenotati": nil,
		"sede": nil, "turno": nil, "attiva": false, "verbale": nil, "ref": nil,
	}
	for k, v := range o {
		p[k] = v
	}
	return p
}

func appelloTest(codice, dataEsame string, extra M) M {
	a := M{
		"insegnamento": codice, "idCorIns": nil, "cfu": nil, "codice": codice,
		"canale": nil, "docente": nil, "sessione": "INVERNALE", "appello": "I",
		"dataEsame": dataEsame, "ora": nil, "aula": nil,
		"inizioPrenotazione": "2026-12-01", "finePrenotazione": "2027-01-05",
		"stato": "chiuso",
	}
	for k, v := range extra {
		a[k] = v
	}
	return a
}

func numOf(t *testing.T, v any) float64 {
	t.Helper()
	n, ok := toFloat(v)
	if !ok {
		t.Fatalf("expected number, got %#v (%T)", v, v)
	}
	return n
}

func listOf(t *testing.T, v any) []M {
	t.Helper()
	s := asSlice(v)
	if s == nil {
		t.Fatalf("expected slice, got %#v (%T)", v, v)
	}
	return s
}

func objectOf(t *testing.T, v any) M {
	t.Helper()
	m := asMap(v)
	if m == nil {
		t.Fatalf("expected object, got %#v (%T)", v, v)
	}
	return m
}
