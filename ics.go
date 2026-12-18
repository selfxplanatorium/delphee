package main

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// iCalendar (RFC 5545) export of exams: bookings and planned sessions. Delphi
// gives a date for every booking and a start time only in the booking
// details; without a time the event is all-day. Exams have no end time
// upstream, so timed events get a fixed two-hour duration.

const icsExamDuration = "PT2H"

// Europe/Rome with the EU daylight-saving rules, so clients that need an
// explicit VTIMEZONE (RFC 5545 requires one for every TZID) place the exam
// at the right local time.
var icsVtimezoneRome = []string{
	"BEGIN:VTIMEZONE",
	"TZID:Europe/Rome",
	"BEGIN:STANDARD",
	"DTSTART:19701025T030000",
	"RRULE:FREQ=YEARLY;BYMONTH=10;BYDAY=-1SU",
	"TZOFFSETFROM:+0200",
	"TZOFFSETTO:+0100",
	"TZNAME:CET",
	"END:STANDARD",
	"BEGIN:DAYLIGHT",
	"DTSTART:19700329T020000",
	"RRULE:FREQ=YEARLY;BYMONTH=3;BYDAY=-1SU",
	"TZOFFSETFROM:+0100",
	"TZOFFSETTO:+0200",
	"TZNAME:CEST",
	"END:DAYLIGHT",
	"END:VTIMEZONE",
}

var icsTimeRe = regexp.MustCompile(`^(\d{1,2})[:.](\d{2})`)

func icsEscapeText(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, ";", `\;`)
	s = strings.ReplaceAll(s, ",", `\,`)
	s = strings.ReplaceAll(s, "\r\n", `\n`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return s
}

// Content lines are limited to 75 octets; longer ones continue on lines that
// start with a space. Splits on code points so a multi-byte character is never
// cut in half.
func icsFold(line string) string {
	out := []string{}
	var cur strings.Builder
	bytes := 0
	for _, r := range line {
		n := utf8.RuneLen(r)
		if n < 0 {
			n = 1
		}
		limit := 75
		if len(out) > 0 {
			limit = 74
		}
		if bytes+n > limit {
			out = append(out, cur.String())
			cur.Reset()
			bytes = 0
		}
		cur.WriteRune(r)
		bytes += n
	}
	out = append(out, cur.String())
	return strings.Join(out, "\r\n ")
}

func icsUTCStamp(t time.Time) string {
	return t.UTC().Format("20060102T150405Z")
}

// One calendar entry. `time` is local Rome time ("HH:MM"); without it the
// event is all-day.
func icsVevent(e M, stamp string) []string {
	date := strings.ReplaceAll(str(e["date"]), "-", "")
	m := icsTimeRe.FindStringSubmatch(str(e["time"]))
	var start []string
	if m != nil {
		hh := m[1]
		if len(hh) == 1 {
			hh = "0" + hh
		}
		start = []string{
			"DTSTART;TZID=Europe/Rome:" + date + "T" + hh + m[2] + "00",
			"DURATION:" + icsExamDuration,
		}
	} else {
		start = []string{"DTSTART;VALUE=DATE:" + date}
	}
	lines := []string{
		"BEGIN:VEVENT",
		"UID:" + str(e["uid"]) + "@delphee",
		"DTSTAMP:" + stamp,
	}
	lines = append(lines, start...)
	lines = append(lines, "SUMMARY:"+icsEscapeText(str(e["summary"])))
	if location := str(e["location"]); location != "" {
		lines = append(lines, "LOCATION:"+icsEscapeText(location))
	}
	if description := str(e["description"]); description != "" {
		lines = append(lines, "DESCRIPTION:"+icsEscapeText(description))
	}
	lines = append(lines, "END:VEVENT")
	return lines
}

func calendar(name string, events []M, now time.Time) string {
	stamp := icsUTCStamp(now)
	lines := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Delphee//Esami//IT",
		"CALSCALE:GREGORIAN",
		"X-WR-CALNAME:" + icsEscapeText(name),
	}
	lines = append(lines, icsVtimezoneRome...)
	for _, e := range events {
		lines = append(lines, icsVevent(e, stamp)...)
	}
	lines = append(lines, "END:VCALENDAR")
	folded := make([]string, len(lines))
	for i, line := range lines {
		folded[i] = icsFold(line)
	}
	return strings.Join(folded, "\r\n") + "\r\n"
}

func prenotazioniCalendar(items []M, now time.Time) string {
	events := make([]M, 0, len(items))
	for _, item := range items {
		p := derivedMap(item["prenotazione"])
		dataEsame := str(p["dataEsame"])
		if dataEsame == "" {
			continue
		}
		d := derivedMap(item["dettaglio"])

		summaryName := "insegnamento"
		if p != nil {
			if v, ok := p["insegnamento"]; ok && v != nil {
				summaryName = str(v)
			}
		}

		locParts := []string{}
		if v := str(icsMapValue(d, "edificio")); v != "" {
			locParts = append(locParts, v)
		}
		if v := str(icsMapValue(d, "aula")); v != "" {
			locParts = append(locParts, v)
		}
		location := strings.Join(locParts, ", ")

		descParts := []string{}
		if v := str(p["appello"]); v != "" {
			descParts = append(descParts, "Appello "+v)
		}
		if v := str(icsCoalesce(d, "modalita", p, "tipologia")); v != "" {
			descParts = append(descParts, v)
		}
		if v := str(icsCoalesce(d, "docente", p, "docente")); v != "" {
			descParts = append(descParts, "Docente: "+v)
		}
		if v := str(icsMapValue(d, "numeroPrenotazione")); v != "" {
			descParts = append(descParts, "Prenotazione n. "+v)
		}
		if v := str(icsMapValue(d, "comunicazioni")); v != "" {
			descParts = append(descParts, v)
		}
		description := ""
		if len(descParts) > 0 {
			description = strings.Join(descParts, "\n")
		}

		ref := derivedMap(p["ref"])
		events = append(events, M{
			"uid":         "prenotazione-" + str(icsCoalesce(ref, "id", p, "dataEsame")),
			"date":        dataEsame,
			"time":        str(icsMapValue(d, "orario")),
			"summary":     "Esame: " + summaryName,
			"location":    location,
			"description": description,
		})
	}
	return calendar("Esami prenotati", events, now)
}

// icsMapValue reads a key from a nullable map, returning nil when the map or
// key is absent/null.
func icsMapValue(m M, key string) any {
	if m == nil {
		return nil
	}
	v, ok := m[key]
	if !ok {
		return nil
	}
	return v
}

// icsCoalesce mirrors TS's `m1?.k1 ?? m2.k2`: the first non-nullish value.
func icsCoalesce(m1 M, k1 string, m2 M, k2 string) any {
	if v := icsMapValue(m1, k1); v != nil {
		return v
	}
	return icsMapValue(m2, k2)
}
