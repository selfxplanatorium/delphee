package parse

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

var (
	partialQualifiers = []string{"OTTIMO", "BUONO", "DISTINTO", "DISCRETO", "SUFFICIENTE"}
	idoneoQualifiers  = []string{"IDONEO", "APPROVATO", "PASS"}
	failedQualifiers  = []string{"RITIRATO", "RESPINTO", "BOCCIATO", "ASSENTE", "INSUFFICIENTE"}

	rendBlockRe    = regexp.MustCompile(`(?i)Esami validi`)
	rendEsamiRe    = regexp.MustCompile(`(?i)Esami validi:\s*(\d+)`)
	rendCfuEsamiRe = regexp.MustCompile(`(?i)CFU Esami validi:\s*(\d+)`)
	rendIdoneRe    = regexp.MustCompile(`(?i)Idoneit(?:à|a):\s*(\d+)`)
	rendCfuIdoneRe = regexp.MustCompile(`(?i)CFU Idoneit(?:à|a):\s*(\d+)`)
	rendAritRe     = regexp.MustCompile(`(?i)Media aritmetica:\s*([\d.,]+)`)
	rendPondRe     = regexp.MustCompile(`(?i)Media ponderata:\s*([\d.,]+)`)

	lodeRe     = regexp.MustCompile(`30\s*E\s*LODE|30L`)
	trent30Re  = regexp.MustCompile(`^(\d{1,2})\s*/\s*30$`)
	trentRe    = regexp.MustCompile(`^(\d{1,2})$`)
	esameRe    = regexp.MustCompile(`^(\d{6,9})\s+(.+)$`)
	aaMatchRe  = regexp.MustCompile(`(\d{4}/\d{4})`)
	verbaleBad = regexp.MustCompile(`^[-\s]*$|^---$`)

	profRe   = regexp.MustCompile(`(?i)^prof\.\s*`)
	laureaRe = regexp.MustCompile(`(?i)Conseguita\s+(?:laurea[^.]*?)\s+in\s+(.+?)\s+in data\s+(\d{1,2}/\d{1,2}/\d{4})(?:\s+con la votazione di\s+([\d/]+|[\d]+ e lode|[\dL/]+))?`)
)

func group(re *regexp.Regexp, s string) string {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

func firstGroup(re *regexp.Regexp, s string) any {
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return nil
	}
	return m[1]
}

func containsAny(s string, needles []string) bool {
	for _, n := range needles {
		if strings.Contains(s, n) {
			return true
		}
	}
	return false
}

func buildVoto(votoRaw, noteRaw string, cfuNil bool) (any, any, string, bool) {
	voto := strings.ToUpper(Clean(votoRaw))
	note := strings.ToUpper(Clean(noteRaw))
	combined := voto + " " + note

	if containsAny(combined, failedQualifiers) {
		return nil, nil, "non_superato", false
	}
	if lodeRe.MatchString(voto) {
		return M{"tipo": "trentesimi", "valore": 30, "lode": true}, "30 e lode", "superato", false
	}
	var trent []string
	if m := trent30Re.FindStringSubmatch(voto); m != nil {
		trent = m
	} else if m := trentRe.FindStringSubmatch(voto); m != nil {
		trent = m
	}
	if trent != nil {
		var v int
		fmt.Sscanf(trent[1], "%d", &v)
		if v >= 18 && v <= 30 {
			return M{"tipo": "trentesimi", "valore": v, "lode": false}, fmt.Sprintf("%d/30", v), "superato", false
		}
	}
	if containsAny(voto, idoneoQualifiers) {
		return M{"tipo": "qualifica", "valore": "IDONEO"}, "IDONEO", "idoneo", false
	}
	for _, q := range partialQualifiers {
		if strings.Contains(voto, q) {
			return M{"tipo": "qualifica", "valore": q}, q, "superato", false
		}
	}
	if voto == "" {
		return nil, nil, "in_corso", cfuNil
	}
	return M{"tipo": "qualifica", "valore": voto}, Clean(votoRaw), "in_corso", false
}

func carrieraRow(tr *goquery.Selection) M {
	cells := tr.Find("td.esamidispari, td.esamipari")
	if cells.Length() < 7 {
		return nil
	}
	at := func(i int) string { return Clean(cells.Eq(i).Text()) }

	esameCell := at(1)
	var codice any
	nome := esameCell
	if m := esameRe.FindStringSubmatch(esameCell); m != nil {
		codice = m[1]
		nome = m[2]
	}

	var aa any
	if m := aaMatchRe.FindStringSubmatch(at(3)); m != nil {
		aa = m[1]
	} else {
		for i := 10; i < cells.Length(); i++ {
			if m := aaMatchRe.FindStringSubmatch(at(i)); m != nil {
				aa = m[1]
				break
			}
		}
	}

	cfu := Float(at(5))
	voto, votoLabel, stato, isPartial := buildVoto(at(6), at(7), cfu == nil)

	verbaleRaw := at(9)
	var verbale any
	if !verbaleBad.MatchString(verbaleRaw) && verbaleRaw != "" {
		verbale = verbaleRaw
	}

	return M{
		"numero":         Int(at(0)),
		"codice":         codice,
		"nome":           nome,
		"ssd":            nonEmpty(at(2)),
		"annoAccademico": aa,
		"data":           Date(at(4)),
		"cfu":            cfu,
		"voto":           voto,
		"votoLabel":      votoLabel,
		"note":           nonEmpty(at(7)),
		"tipoAttivita":   nonEmpty(at(8)),
		"verbale":        verbale,
		"stato":          stato,
		"isPartial":      isPartial,
	}
}

func buildRendimento(doc *goquery.Document) M {
	text := ""
	doc.Find("td.riepilogo").Each(func(_ int, sel *goquery.Selection) {
		t := Clean(sel.Text())
		if rendBlockRe.MatchString(t) {
			text = t
		}
	})
	return M{
		"esamiValidi":     Int(group(rendEsamiRe, text)),
		"cfuEsamiValidi":  Int(group(rendCfuEsamiRe, text)),
		"idoneita":        Int(group(rendIdoneRe, text)),
		"cfuIdoneita":     Int(group(rendCfuIdoneRe, text)),
		"mediaAritmetica": Float(group(rendAritRe, text)),
		"mediaPonderata":  Float(group(rendPondRe, text)),
	}
}

// Carriera parses esamiVerbalizzati.jsp.
func Carriera(html string) M {
	doc := Load(html)
	esami := []M{}
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		if tr.Find("td.esamidispari, td.esamipari").Length() < 7 {
			return
		}
		if e := carrieraRow(tr); e != nil {
			esami = append(esami, e)
		}
	})
	return M{
		"header":     Header(doc),
		"esami":      esami,
		"rendimento": buildRendimento(doc),
	}
}

func sectionKey(raw string) string {
	part := raw
	if i := strings.Index(raw, "("); i >= 0 {
		part = raw[:i]
	}
	return strings.ToLower(Clean(part))
}

func parseSections(doc *goquery.Document) map[string]map[string]string {
	sections := map[string]map[string]string{}
	var current map[string]string
	doc.Find("table.tabelladatipersonali tr").Each(func(_ int, tr *goquery.Selection) {
		header := tr.Find("td.boxsfondotabella").First()
		if header.Length() > 0 {
			clone := header.Clone()
			clone.Find("a").Remove()
			key := sectionKey(clone.Text())
			current = map[string]string{}
			sections[key] = current
			return
		}
		label := tr.Find("td.text").First()
		if label.Length() > 0 && current != nil {
			value := label.NextAllFiltered("td.dati").First()
			k := Clean(label.Text())
			if k != "" {
				current[strings.ToLower(k)] = Clean(value.Text())
			}
		}
	})
	return sections
}

func sectionGet(sections map[string]map[string]string, section, label string) any {
	sec, ok := sections[section]
	if !ok {
		return nil
	}
	v, ok := sec[strings.ToLower(label)]
	if !ok {
		return nil
	}
	return Null(v)
}

func buildIndirizzo(sections map[string]map[string]string, key string) M {
	return M{
		"indirizzo": sectionGet(sections, key, "Indirizzo"),
		"comune":    sectionGet(sections, key, "Comune"),
		"provincia": sectionGet(sections, key, "Provincia"),
		"cap":       sectionGet(sections, key, "CAP"),
		"telefono":  sectionGet(sections, key, "Telefono"),
	}
}

// Anagrafica parses datiStudente.jsp, resolving the photo URL against base.
func Anagrafica(html, base string) M {
	doc := Load(html)
	sections := parseSections(doc)

	var fotoUrl any
	if src, ok := doc.Find("table.tabelladatipersonali img").First().Attr("src"); ok && src != "" {
		if ref, err := url.Parse(src); err == nil {
			if baseURL, err := url.Parse(base); err == nil {
				fotoUrl = baseURL.ResolveReference(ref).String()
			}
		}
	}

	aaUltimaRaw := sectionGet(sections, "carriera universitaria", "AA ultima iscrizione")
	aaUltima := aaUltimaRaw
	if s, ok := aaUltimaRaw.(string); ok {
		if m := aaMatchRe.FindStringSubmatch(s); m != nil {
			aaUltima = m[1]
		}
	}
	annoCorsoLabel := sectionGet(sections, "carriera universitaria", "Anno di Corso")

	return M{
		"cognome":             sectionGet(sections, "anagrafica", "Cognome"),
		"nome":                sectionGet(sections, "anagrafica", "Nome"),
		"codiceFiscale":       sectionGet(sections, "anagrafica", "Codice Fiscale"),
		"dataNascita":         Date(mapValueString(sectionGet(sections, "anagrafica", "Data di Nascita"))),
		"comuneNascita":       sectionGet(sections, "anagrafica", "Comune di Nascita"),
		"provinciaNascita":    sectionGet(sections, "anagrafica", "Provincia"),
		"nazioneCittadinanza": sectionGet(sections, "anagrafica", "Nazione di cittadinanza"),
		"cellulare":           sectionGet(sections, "anagrafica", "Cellulare"),
		"email":               sectionGet(sections, "anagrafica", "E-Mail"),
		"skype":               sectionGet(sections, "anagrafica", "Skype"),
		"residenza":           buildIndirizzo(sections, "residenza"),
		"domicilio":           buildIndirizzo(sections, "domicilio"),
		"matricola":           sectionGet(sections, "carriera universitaria", "Matricola"),
		"facolta":             sectionGet(sections, "carriera universitaria", "Facoltà"),
		"corso":               sectionGet(sections, "carriera universitaria", "Corso"),
		"tipologiaCorso":      sectionGet(sections, "carriera universitaria", "Tipologia Corso"),
		"sedeCorso":           sectionGet(sections, "carriera universitaria", "Sede del Corso"),
		"codiceCorso":         sectionGet(sections, "carriera universitaria", "Codice Corso"),
		"annoCorso":           Int(mapValueString(annoCorsoLabel)),
		"annoCorsoLabel":      annoCorsoLabel,
		"aaImmatricolazione":  sectionGet(sections, "carriera universitaria", "AA immatricolazione"),
		"aaUltimaIscrizione":  aaUltima,
		"statoCarriera":       nil,
		"laurea":              nil,
		"fotoUrl":             fotoUrl,
	}
}

// Dashboard parses the post-login dashboard "Dati carriera" cell.
func Dashboard(html string) M {
	doc := Load(html)
	text := Clean(doc.Find("body").Text())

	var laurea any
	if m := laureaRe.FindStringSubmatch(text); m != nil {
		laurea = M{
			"corso":     Null(m[1]),
			"data":      Date(m[2]),
			"votazione": Null(m[3]),
		}
	}
	var statoCarriera any
	if laurea != nil {
		statoCarriera = "Carriera studente conclusa"
	}
	return M{
		"statoCarriera": statoCarriera,
		"laurea":        laurea,
	}
}

// Verbali parses studenti/esami/verbaliNonChiusi.jsp.
func Verbali(html string) M {
	doc := Load(html)
	verbali := []M{}
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.Find("td.esamidispari, td.esamipari")
		if cells.Length() < 7 {
			return
		}
		at := func(i int) string { return Clean(cells.Eq(i).Text()) }
		docenteRaw := at(2)
		docente := strings.TrimSpace(profRe.ReplaceAllString(docenteRaw, ""))
		var aa any
		if m := aaMatchRe.FindStringSubmatch(at(3)); m != nil {
			aa = m[1]
		}
		verbali = append(verbali, M{
			"numero":         Int(at(0)),
			"nome":           nonEmpty(at(1)),
			"docente":        nonEmpty(docente),
			"annoAccademico": aa,
			"data":           Date(at(4)),
			"cfu":            Float(at(5)),
			"verbale":        nonEmpty(at(6)),
		})
	})
	return M{
		"header":  Header(doc),
		"verbali": verbali,
	}
}

// Pendenti parses studenti/esami/esamiPendenti.jsp.
func Pendenti(html string) M {
	doc := Load(html)
	esami := []M{}
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.Find("td.esamidispari, td.esamipari")
		if cells.Length() < 9 {
			return
		}
		at := func(i int) string { return Clean(cells.Eq(i).Text()) }
		esameCell := at(1)
		var codice any
		nome := esameCell
		if m := esameRe.FindStringSubmatch(esameCell); m != nil {
			codice = m[1]
			nome = m[2]
		}
		var aa any
		if m := aaMatchRe.FindStringSubmatch(at(3)); m != nil {
			aa = m[1]
		}
		esami = append(esami, M{
			"numero":         Int(at(0)),
			"codice":         codice,
			"nome":           nonEmpty(nome),
			"ssd":            nonEmpty(at(2)),
			"annoAccademico": aa,
			"data":           Date(at(4)),
			"cfu":            Float(at(5)),
			"esito":          nonEmpty(at(6)),
			"voto":           nonEmpty(at(7)),
			"verbale":        nonEmpty(at(8)),
		})
	})
	return M{
		"header": Header(doc),
		"esami":  esami,
	}
}
