package main

import (
	"errors"
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/selfxplanatorium/delphee/internal/insights"
	"github.com/selfxplanatorium/delphee/internal/portal"
)

// derived routes compose raw portal sources. Validation, headers and cache
// handling belong to the caller; ICS routes return the calendar text.
func (a *api) derived(path string, q url.Values) (any, error) {
	switch path {
	case "/carriera/insights":
		m, err := a.getInsights(a.now)
		return m, err
	case "/carriera/esami":
		m, err := a.getEsami(q)
		return m, err
	case "/carriera/sessione":
		m, err := a.getSessione(derivedEscludi(q), a.now)
		return m, err
	case "/carriera/sessione.ics":
		s, err := a.getSessioneIcs(derivedEscludi(q), a.now)
		return s, err
	case "/prenotazioni/dossier":
		m, err := a.getDossier(q, a.now)
		return m, err
	case "/prenotazioni/calendario.ics":
		s, err := a.getPrenotazioniIcs(a.now)
		return s, err
	default:
		return nil, fmt.Errorf("derived: unknown path %q", path)
	}
}

// getInsights combines the exam record (required) with every other source
// best-effort (non-credential failures contribute nothing).
func (a *api) getInsights(now time.Time) (M, error) {
	raw, err := a.get("/carriera", nil)
	if err != nil {
		return nil, err
	}
	carriera := derivedMap(raw)

	piano, err := a.derivedOptional("/piano", nil)
	if err != nil {
		return nil, err
	}
	prenotazioni, err := a.derivedOptional("/prenotazioni", nil)
	if err != nil {
		return nil, err
	}
	tasse, err := a.derivedOptional("/tasse", nil)
	if err != nil {
		return nil, err
	}
	anagrafica, err := a.derivedOptional("/anagrafica", nil)
	if err != nil {
		return nil, err
	}
	isee, err := a.derivedOptional("/tasse/isee", nil)
	if err != nil {
		return nil, err
	}

	oggi := derivedToday(now)
	return insights.BuildFull(carriera, prenotazioni, piano, tasse, anagrafica, isee, oggi), nil
}

func (a *api) derivedOptional(path string, q url.Values) (M, error) {
	raw, err := a.get(path, q)
	if err != nil {
		if errors.Is(err, portal.ErrCredentials) {
			return nil, err
		}
		return nil, nil
	}
	return derivedMap(raw), nil
}

func (a *api) appelliFuturi(now time.Time) ([]M, error) {
	aa := currentAA(now)
	yearPart := aa
	if i := strings.IndexByte(aa, '/'); i >= 0 {
		yearPart = aa[:i]
	}
	y, _ := strconv.Atoi(yearPart)
	anni := []string{fmt.Sprintf("%d/%d", y-1, y), aa}

	out := []M{}
	for _, anno := range anni {
		raw, err := a.get("/appelli", url.Values{"anno": {anno}})
		if err != nil {
			return nil, err
		}
		out = append(out, derivedMaps(raw)...)
	}
	return out, nil
}

func (a *api) getSessione(escludi map[string]bool, now time.Time) (M, error) {
	pianoRaw, err := a.get("/piano", nil)
	if err != nil {
		return nil, err
	}
	prenotazioniRaw, err := a.get("/prenotazioni", nil)
	if err != nil {
		return nil, err
	}
	appelli, err := a.appelliFuturi(now)
	if err != nil {
		return nil, err
	}
	return insights.Sessione(
		derivedMap(pianoRaw),
		derivedMap(prenotazioniRaw),
		appelli,
		escludi,
		derivedToday(now),
	), nil
}

func (a *api) getSessioneIcs(escludi map[string]bool, now time.Time) (string, error) {
	sessione, err := a.getSessione(escludi, now)
	if err != nil {
		return "", err
	}
	pianificati := derivedMaps(sessione["pianificati"])
	events := make([]M, 0, len(pianificati))
	for _, p := range pianificati {
		appello := derivedMap(p["appello"])
		summary := "Esame (da prenotare): " + str(p["nome"])
		if derivedTruthy(p["prenotato"]) {
			summary = "Esame: " + str(p["nome"])
		}
		parts := []string{}
		if v := str(appello["appello"]); v != "" {
			parts = append(parts, "Appello "+v)
		}
		if v := str(appello["docente"]); v != "" {
			parts = append(parts, "Docente: "+v)
		}
		inizio := str(appello["inizioPrenotazione"])
		fine := str(appello["finePrenotazione"])
		if inizio != "" && fine != "" {
			parts = append(parts, "Prenotazioni dal "+inizio+" al "+fine)
		}
		description := ""
		if len(parts) > 0 {
			description = strings.Join(parts, "\n")
		}
		events = append(events, M{
			"uid":         "sessione-" + str(p["codice"]) + "-" + str(appello["dataEsame"]),
			"date":        str(appello["dataEsame"]),
			"time":        str(appello["ora"]),
			"summary":     summary,
			"location":    str(appello["aula"]),
			"description": description,
		})
	}
	return calendar("Sessione pianificata", events, now), nil
}

func (a *api) getDossier(q url.Values, now time.Time) (M, error) {
	oggi := derivedToday(now)
	id := q.Get("id")
	index := q.Get("index")
	ordine := q.Get("ordine")

	dettaglioRaw, err := a.get("/prenotazioni/dettaglio", url.Values{
		"id":     {id},
		"index":  {index},
		"ordine": {ordine},
	})
	if err != nil {
		return nil, err
	}
	dettaglio := derivedMap(dettaglioRaw)

	listaRaw, err := a.get("/prenotazioni", nil)
	if err != nil {
		return nil, err
	}
	lista := derivedMap(listaRaw)

	codice := ""
	for _, p := range derivedMaps(lista["prenotazioni"]) {
		ref := derivedMap(p["ref"])
		if ref != nil && str(ref["id"]) == id {
			codice = str(p["codice"])
			break
		}
	}

	var tentativi any
	var info any
	if codice != "" {
		carrieraRaw, err := a.get("/carriera", nil)
		if err != nil {
			return nil, err
		}
		carriera := derivedMap(carrieraRaw)
		tentativi = insights.Tentativi(codice, carriera, lista, oggi)

		appelli, err := a.appelliFuturi(now)
		if err != nil {
			if errors.Is(err, portal.ErrCredentials) {
				return nil, err
			}
		} else {
			idCorIns := ""
			for _, ap := range appelli {
				if str(ap["codice"]) == codice && str(ap["idCorIns"]) != "" {
					idCorIns = str(ap["idCorIns"])
					break
				}
			}
			if idCorIns != "" {
				raw, err := a.get("/appelli/info", url.Values{"idCorIns": {idCorIns}})
				if err != nil {
					if errors.Is(err, portal.ErrCredentials) {
						return nil, err
					}
				} else {
					info = derivedMap(raw)
				}
			}
		}
	}

	var giorni any
	if dataEsame := str(dettaglio["dataEsame"]); dataEsame != "" {
		esameDate, err1 := time.Parse("2006-01-02", dataEsame)
		oggiDate, err2 := time.Parse("2006-01-02", oggi)
		if err1 == nil && err2 == nil {
			giorni = int(math.Round(esameDate.Sub(oggiDate).Hours() / 24))
		}
	}

	return M{
		"dettaglio": dettaglio,
		"tentativi": tentativi,
		"info":      info,
		"giorni":    giorni,
	}, nil
}

func (a *api) getPrenotazioniIcs(now time.Time) (string, error) {
	today := derivedToday(now)
	raw, err := a.get("/prenotazioni", nil)
	if err != nil {
		return "", err
	}
	lista := derivedMap(raw)

	items := []M{}
	for _, p := range derivedMaps(lista["prenotazioni"]) {
		dataEsame := str(p["dataEsame"])
		if dataEsame == "" || dataEsame < today {
			continue
		}
		var dettaglio M
		if ref := derivedMap(p["ref"]); ref != nil {
			dettaglioRaw, err := a.get("/prenotazioni/dettaglio", url.Values{
				"id":     {str(ref["id"])},
				"index":  {str(ref["index"])},
				"ordine": {str(ref["ordine"])},
			})
			if err != nil {
				if errors.Is(err, portal.ErrCredentials) {
					return "", err
				}
			} else {
				dettaglio = derivedMap(dettaglioRaw)
			}
		}
		items = append(items, M{"prenotazione": p, "dettaglio": dettaglio})
	}
	return prenotazioniCalendar(items, now), nil
}

func (a *api) getEsami(q url.Values) (M, error) {
	raw, err := a.get("/carriera", nil)
	if err != nil {
		return nil, err
	}
	return insights.Esami(derivedMap(raw), q), nil
}

func derivedEscludi(q url.Values) map[string]bool {
	out := map[string]bool{}
	vals := q["escludi"]
	if len(vals) != 1 {
		return out
	}
	for _, part := range strings.Split(vals[0], ",") {
		s := strings.TrimSpace(part)
		if len(s) >= 1 && len(s) <= 12 && derivedDigits(s) {
			out[s] = true
		}
	}
	return out
}

func derivedDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func derivedMap(v any) M {
	m, _ := v.(M)
	return m
}

func derivedMaps(v any) []M {
	switch list := v.(type) {
	case []M:
		return list
	case []any:
		out := make([]M, 0, len(list))
		for _, item := range list {
			if m, ok := item.(M); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func derivedToday(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

func derivedTruthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case int:
		return x != 0
	case int64:
		return x != 0
	case float64:
		return x != 0
	default:
		return true
	}
}
