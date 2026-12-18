package main

import (
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPrenotazioniCalendar(t *testing.T) {
	base := M{
		"insegnamento":     "LINGUA POLACCA 2 (UNICO)",
		"cfu":              12,
		"codice":           "8048199",
		"docente":          "AMENTA",
		"annoAccademico":   "2025/2026",
		"tipologia":        "ESAME FINALE",
		"finePrenotazione": "2026-06-14",
		"dataEsame":        "2026-06-17",
		"appello":          "I",
		"posizione":        2,
		"prenotati":        2,
		"sede":             nil,
		"turno":            nil,
		"attiva":           true,
		"verbale":          nil,
		"ref":              M{"id": "4824144", "index": "0", "ordine": "2"},
	}
	dettaglio := M{
		"insegnamento":       "LINGUA POLACCA 2 (UNICO)",
		"docente":            "AMENTA ALESSANDRO",
		"annoAccademico":     "2025/2026",
		"dataEsame":          "2026-06-17",
		"orario":             "11:00",
		"inizioPrenotazione": nil,
		"finePrenotazione":   nil,
		"modalita":           "ORALE",
		"tipologia":          "ESAME FINALE",
		"appello":            "I",
		"sessione":           "ESTIVA",
		"edificio":           "B",
		"aula":               "STUDIO 38",
		"comunicazioni":      "L'esame, se possibile; inizia presto",
		"numeroPrenotazione": "4832919",
		"moduli":             []M{},
	}
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)

	ics := prenotazioniCalendar([]M{{"prenotazione": base, "dettaglio": dettaglio}}, now)
	lines := strings.Split(ics, "\r\n")

	t.Run("uses CRLF line endings and wraps the events in one calendar", func(t *testing.T) {
		if !strings.HasSuffix(ics, "END:VCALENDAR\r\n") {
			t.Fatal("calendar does not end with END:VCALENDAR CRLF")
		}
		if regexp.MustCompile(`[^\r]\n`).MatchString(ics) {
			t.Fatal("calendar contains a bare LF")
		}
		if got := strings.Count(ics, "BEGIN:VEVENT"); got != 1 {
			t.Fatalf("got %d VEVENTs, want 1", got)
		}
	})

	t.Run("gives a timed event in Rome time with a fixed duration", func(t *testing.T) {
		if !slices.Contains(lines, "DTSTART;TZID=Europe/Rome:20260617T110000") {
			t.Fatal("missing Rome DTSTART")
		}
		if !slices.Contains(lines, "DURATION:PT2H") {
			t.Fatal("missing fixed duration")
		}
		if !strings.Contains(ics, "BEGIN:VTIMEZONE") {
			t.Fatal("missing VTIMEZONE")
		}
	})

	t.Run("escapes commas and semicolons in text values", func(t *testing.T) {
		if !slices.Contains(lines, `LOCATION:B\, STUDIO 38`) {
			t.Fatal("location escaping mismatch")
		}
		unfolded := regexp.MustCompile(`\r\n `).ReplaceAllString(ics, "")
		if !strings.Contains(unfolded, `L'esame\, se possibile\; inizia presto`) {
			t.Fatal("description escaping mismatch")
		}
	})

	t.Run("folds lines longer than 75 octets", func(t *testing.T) {
		for _, l := range lines {
			if len(l) > 75 {
				t.Fatalf("line is %d octets: %q", len(l), l)
			}
		}
	})

	t.Run("falls back to an all-day event without details", func(t *testing.T) {
		allDay := prenotazioniCalendar([]M{{"prenotazione": base, "dettaglio": nil}}, now)
		if !strings.Contains(allDay, "DTSTART;VALUE=DATE:20260617") {
			t.Fatal("missing all-day DTSTART")
		}
		if strings.Contains(allDay, "DURATION") {
			t.Fatal("all-day event should not have DURATION")
		}
	})
}
