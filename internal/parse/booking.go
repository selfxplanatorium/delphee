package parse

import (
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

var (
	bookingIDCorInsRe        = regexp.MustCompile(`idCorIns=(\d+)`)
	bookingPostiRe           = regexp.MustCompile(`(?i)(\d+)\s*su\s*(\d+)`)
	bookingAnnoAccademicoRe  = regexp.MustCompile(`(\d{4}/\d{4})`)
	bookingGreenGifRe        = regexp.MustCompile(`(?i)green\.gif`)
	bookingNumericIDRe       = regexp.MustCompile(`^\d+$`)
	bookingBrRe              = regexp.MustCompile(`(?i)<br\s*/?>`)
	bookingNonIndicatoRe     = regexp.MustCompile(`(?i)^non indicato$`)
	bookingHorizontalSpaceRe = regexp.MustCompile(`[ \t]+`)
	bookingCorsoDescRe       = regexp.MustCompile(`^(\d{6,9})\s*-\s*(.+)$`)
)

// ---- Appelli ----

type appelliColumn struct {
	key      string
	keywords []string
}

var appelliColumns = []appelliColumn{
	{key: "codice", keywords: []string{"codice"}},
	{key: "insegnamento", keywords: []string{"insegnamento", "esame", "materia"}},
	{key: "data", keywords: []string{"data", "appello"}},
	{key: "postiDisponibili", keywords: []string{"disponibili", "posti"}},
	{key: "iscritti", keywords: []string{"iscritti", "prenotati"}},
	{key: "stato", keywords: []string{"stato"}},
}

func appelliHeaders(table *goquery.Selection) []string {
	headers := []string{}
	table.Find("tr").First().Find("td, th").Each(func(_ int, cell *goquery.Selection) {
		headers = append(headers, strings.ToLower(Clean(cell.Text())))
	})
	return headers
}

func findAppelliTable(doc *goquery.Document) *goquery.Selection {
	var found *goquery.Selection
	doc.Find("table").Each(func(_ int, table *goquery.Selection) {
		if found != nil {
			return
		}
		headers := appelliHeaders(table)
		hasData := false
		hasCode := false
		for _, h := range headers {
			if strings.Contains(h, "data") {
				hasData = true
			}
			if strings.Contains(h, "codice") || strings.Contains(h, "esame") {
				hasCode = true
			}
		}
		if hasData && hasCode {
			found = table
		}
	})
	return found
}

func resolveAppelliColumns(headers []string) map[string]int {
	cols := map[string]int{}
	for _, col := range appelliColumns {
		for i, h := range headers {
			matched := false
			for _, kw := range col.keywords {
				if strings.Contains(h, kw) {
					matched = true
					break
				}
			}
			if matched {
				cols[col.key] = i
				break
			}
		}
	}
	return cols
}

func bookingNumberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int8:
		return float64(n), true
	case int16:
		return float64(n), true
	case int32:
		return float64(n), true
	case int64:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint8:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint64:
		return float64(n), true
	case float32:
		return float64(n), true
	case float64:
		return n, true
	}
	return 0, false
}

func parseAppelloStato(label string, posti any) string {
	t := strings.ToLower(label)
	if strings.Contains(t, "chius") {
		return "chiuso"
	}
	p, hasPosti := bookingNumberValue(posti)
	if strings.Contains(t, "pien") || (hasPosti && p == 0) {
		return "pieno"
	}
	if strings.Contains(t, "apert") || (hasPosti && p > 0) {
		return "aperto"
	}
	return "sconosciuto"
}

func bookingRegexGroup(re *regexp.Regexp, s string, group int) any {
	m := re.FindStringSubmatch(s)
	if len(m) > group && m[group] != "" {
		return m[group]
	}
	return nil
}

func Appelli(html string) []M {
	doc := Load(html)
	table := findAppelliTable(doc)
	if table == nil || table.Length() == 0 {
		return []M{}
	}

	cols := resolveAppelliColumns(appelliHeaders(table))
	out := []M{}
	table.Find("tr").Each(func(i int, tr *goquery.Selection) {
		if i == 0 {
			return
		}
		cells := tr.Find("td")
		if cells.Length() < 2 {
			return
		}
		at := func(key string, fallback int) string {
			idx := fallback
			if found, ok := cols[key]; ok {
				idx = found
			}
			return Clean(cells.Eq(idx).Text())
		}
		postiDisponibili := Int(at("postiDisponibili", 2))
		out = append(out, M{
			"codice":           nonEmpty(at("codice", 0)),
			"insegnamento":     nonEmpty(at("insegnamento", 1)),
			"data":             Date(at("data", 1)),
			"postiDisponibili": postiDisponibili,
			"postiTotali":      nil,
			"iscritti":         Int(at("iscritti", 4)),
			"stato":            parseAppelloStato(at("stato", 5), postiDisponibili),
		})
	})
	return out
}

// ---- Calendario ----

type calendarioGroup struct {
	insegnamento string
	idCorIns     any
	cfu          any
	codice       any
	canale       any
	docente      any
}

func Calendario(html string) []M {
	doc := Load(html)
	var table *goquery.Selection
	doc.Find("table").Each(func(_ int, t *goquery.Selection) {
		if table != nil {
			return
		}
		found := false
		t.Find("td.tabella1").Each(func(_ int, cell *goquery.Selection) {
			if strings.Contains(Clean(cell.Text()), "Denominazione") {
				found = true
			}
		})
		if found {
			table = t
		}
	})
	if table == nil || table.Length() == 0 {
		return []M{}
	}

	out := []M{}
	var group *calendarioGroup
	table.Find("tr").Each(func(i int, tr *goquery.Selection) {
		if i == 0 {
			return
		}
		cells := tr.Find("td")
		if cells.Length() < 9 {
			return
		}
		hasRowspan := false
		cells.Each(func(_ int, cell *goquery.Selection) {
			if _, ok := cell.Attr("rowspan"); ok {
				hasRowspan = true
			}
		})
		off := 0
		if hasRowspan {
			href, _ := cells.Eq(0).Find("a").Attr("href")
			group = &calendarioGroup{
				insegnamento: Clean(cells.Eq(0).Text()),
				idCorIns:     bookingRegexGroup(bookingIDCorInsRe, href, 1),
				cfu:          Int(cells.Eq(1).Text()),
				codice:       nonEmpty(Clean(cells.Eq(2).Text())),
				canale:       nonEmpty(Clean(cells.Eq(4).Text())),
				docente:      nonEmpty(Clean(cells.Eq(5).Text())),
			}
			off = 6
		}
		if group == nil {
			return
		}
		at := func(i int) string {
			return Clean(cells.Eq(off + i).Text())
		}
		gifSrc, _ := cells.Eq(off).Find("img").Attr("src")
		gif := ""
		if gifSrc != "" {
			parts := strings.Split(gifSrc, "/")
			gif = parts[len(parts)-1]
		}
		stato := "sconosciuto"
		switch gif {
		case "green.gif":
			stato = "aperto"
		case "red.gif":
			stato = "chiuso"
		}
		out = append(out, M{
			"insegnamento":       group.insegnamento,
			"idCorIns":           group.idCorIns,
			"cfu":                group.cfu,
			"codice":             group.codice,
			"canale":             group.canale,
			"docente":            group.docente,
			"sessione":           nonEmpty(at(1)),
			"appello":            nonEmpty(at(2)),
			"dataEsame":          Date(at(3)),
			"inizioPrenotazione": Date(at(4)),
			"finePrenotazione":   Date(at(5)),
			"ora":                nonEmpty(at(6)),
			"aula":               nonEmpty(at(7)),
			"stato":              stato,
		})
	})
	return out
}

// ---- Info insegnamento ----

func bookingBlockText(s string) any {
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.ReplaceAll(line, "\u00a0", " ")
		line = bookingHorizontalSpaceRe.ReplaceAllString(line, " ")
		line = strings.TrimSpace(line)
		if line != "" {
			kept = append(kept, line)
		}
	}
	text := strings.Join(kept, "\n")
	if text == "" || bookingNonIndicatoRe.MatchString(text) {
		return nil
	}
	return text
}

func infoValueText(cell *goquery.Selection) any {
	if area := cell.Find("textarea"); area.Length() > 0 {
		return bookingBlockText(area.Text())
	}
	if srcdoc, ok := cell.Find("iframe").Attr("srcdoc"); ok {
		sdoc := Load(srcdoc)
		paras := sdoc.Find("p")
		text := ""
		if paras.Length() > 0 {
			lines := make([]string, 0, paras.Length())
			paras.Each(func(_ int, p *goquery.Selection) {
				lines = append(lines, p.Text())
			})
			text = strings.Join(lines, "\n")
		} else {
			text = sdoc.Text()
		}
		return bookingBlockText(text)
	}
	return bookingBlockText(cell.Text())
}

func Info(html string) M {
	doc := Load(html)
	info := M{
		"obiettivi":          nil,
		"prerequisiti":       nil,
		"metodiInsegnamento": nil,
		"metodiValutazione":  nil,
		"programma":          nil,
	}
	moduli := []M{}
	var modulo M

	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		label := tr.ChildrenFiltered("td.text").First()
		if label.Length() == 0 {
			return
		}
		if colspan, _ := label.Attr("colspan"); colspan == "2" {
			htmlStr, _ := label.Html()
			parts := bookingBrRe.Split(htmlStr, -1)
			partVal := func(i int) any {
				if i >= len(parts) {
					return nil
				}
				return Null(Load(parts[i]).Text())
			}
			partStr := func(i int) string {
				if v, ok := partVal(i).(string); ok {
					return v
				}
				return ""
			}
			modulo = M{
				"nome":      partVal(0),
				"cfu":       Float(partStr(1)),
				"ssd":       partVal(2),
				"docente":   partVal(3),
				"programma": nil,
			}
			moduli = append(moduli, modulo)
			return
		}
		value := tr.ChildrenFiltered("td.dati").First()
		if value.Length() == 0 {
			return
		}
		text := infoValueText(value)
		switch strings.ToLower(Clean(label.Text())) {
		case "obiettivi":
			info["obiettivi"] = text
		case "prerequisiti":
			info["prerequisiti"] = text
		case "metodi di insegnamento":
			info["metodiInsegnamento"] = text
		case "metodi di valutazione":
			info["metodiValutazione"] = text
		case "programma":
			if modulo != nil {
				modulo["programma"] = text
			} else {
				info["programma"] = text
			}
		}
	})
	info["moduli"] = moduli
	return info
}

func bookingDetailGet(fields map[string]string, labels ...string) any {
	for _, l := range labels {
		if v, ok := fields[l]; ok {
			return Null(v)
		}
	}
	return nil
}

func bookingDetailGetDate(fields map[string]string, labels ...string) any {
	for _, l := range labels {
		if v, ok := fields[l]; ok {
			return Date(v)
		}
	}
	return nil
}

func Prenotazioni(html string) M {
	doc := Load(html)
	prenotazioni := []M{}
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.ChildrenFiltered("td.esamidispari, td.esamipari")
		if cells.Length() < 16 {
			return
		}
		at := func(i int) string {
			return Clean(cells.Eq(i).Text())
		}
		posti := bookingPostiRe.FindStringSubmatch(at(10))
		var posizione any
		var prenotati any
		if posti != nil {
			posizione = Int(posti[1])
			prenotati = Int(posti[2])
		}
		form := tr.Find("form").First()
		hidden := func(name string) string {
			v, ok := form.Find(`input[name="` + name + `"]`).Attr("value")
			if !ok {
				return ""
			}
			return strings.TrimSpace(v)
		}
		id := hidden("idPrenotazioneSeguita")
		var ref any
		if id != "" && bookingNumericIDRe.MatchString(id) {
			ref = M{
				"id":     id,
				"index":  hidden("indexPrenotazione"),
				"ordine": hidden("ordine"),
			}
		}
		inner, _ := cells.Eq(13).Html()
		prenotazioni = append(prenotazioni, M{
			"insegnamento":     Null(at(0)),
			"cfu":              Float(at(1)),
			"codice":           Null(at(2)),
			"docente":          Null(at(4)),
			"annoAccademico":   bookingRegexGroup(bookingAnnoAccademicoRe, at(5), 1),
			"tipologia":        Null(at(6)),
			"finePrenotazione": Date(at(7)),
			"dataEsame":        Date(at(8)),
			"appello":          Null(at(9)),
			"posizione":        posizione,
			"prenotati":        prenotati,
			"sede":             Null(at(11)),
			"turno":            Null(at(12)),
			"attiva":           bookingGreenGifRe.MatchString(inner),
			"verbale":          Null(at(15)),
			"ref":              ref,
		})
	})
	return M{"prenotazioni": prenotazioni}
}

func Dettaglio(html string) M {
	doc := Load(html)
	fields := map[string]string{}
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		label := tr.ChildrenFiltered("td.text").First()
		value := tr.ChildrenFiltered("td.dati").First()
		if label.Length() == 0 || value.Length() == 0 {
			return
		}
		fields[strings.ToLower(Clean(label.Text()))] = Clean(value.Text())
	})

	moduli := []M{}
	doc.Find("td.tabella1").First().Closest("table").Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.ChildrenFiltered("td.dati")
		if cells.Length() < 4 {
			return
		}
		at := func(i int) string {
			return Clean(cells.Eq(i).Text())
		}
		moduli = append(moduli, M{
			"nome":    Null(at(0)),
			"docente": Null(at(1)),
			"ssd":     Null(at(2)),
			"cfu":     Float(at(3)),
		})
	})

	return M{
		"insegnamento":       bookingDetailGet(fields, "insegnamento"),
		"docente":            bookingDetailGet(fields, "docente"),
		"annoAccademico":     bookingDetailGet(fields, "anno accademico"),
		"dataEsame":          bookingDetailGetDate(fields, "data esame"),
		"orario":             bookingDetailGet(fields, "orario"),
		"inizioPrenotazione": bookingDetailGetDate(fields, "inizio prenotazione"),
		"finePrenotazione":   bookingDetailGetDate(fields, "fine prenotazione"),
		"modalita":           bookingDetailGet(fields, "modalità"),
		"tipologia":          bookingDetailGet(fields, "tipologia"),
		"appello":            bookingDetailGet(fields, "appello"),
		"sessione":           bookingDetailGet(fields, "sessione", "lab.prenotdettpren.sessione"),
		"edificio":           bookingDetailGet(fields, "edificio"),
		"aula":               bookingDetailGet(fields, "aula"),
		"comunicazioni":      bookingDetailGet(fields, "comunicazioni"),
		"numeroPrenotazione": bookingDetailGet(fields, "numero prenotazione"),
		"moduli":             moduli,
	}
}

func Corsi(html string) M {
	doc := Load(html)
	corsi := []M{}
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.ChildrenFiltered("td.esamidispari, td.esamipari")
		if cells.Length() < 6 {
			return
		}
		at := func(i int) string {
			return Clean(cells.Eq(i).Text())
		}
		desc := bookingCorsoDescRe.FindStringSubmatch(at(0))
		var codice any
		var nome any
		if desc != nil {
			codice = desc[1]
			nome = Null(desc[2])
		} else {
			nome = Null(at(0))
		}
		id, _ := tr.Find(`input[name="idIscrizioneInsegnata"]`).Attr("value")
		id = strings.TrimSpace(id)
		var idVal any
		if bookingNumericIDRe.MatchString(id) {
			idVal = id
		}
		corsi = append(corsi, M{
			"codice":         codice,
			"nome":           nome,
			"annoAccademico": bookingRegexGroup(bookingAnnoAccademicoRe, at(1), 1),
			"cfu":            Float(at(2)),
			"docente":        Null(at(3)),
			"sessione":       Null(at(4)),
			"classeVirtuale": Null(at(5)),
			"id":             idVal,
		})
	})
	return M{"corsi": corsi}
}
