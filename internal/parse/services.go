package parse

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// ---- Bollettini (situazioneRateNew.jsp) ----

func bollParseStudente(doc *goquery.Document) M {
	fields := map[string]string{}
	doc.Find("table#adempi td.intesta").Each(func(_ int, td *goquery.Selection) {
		label := strings.ToLower(Clean(td.Text()))
		value := td.NextAllFiltered("td.cella").First()
		if label != "" && value.Length() > 0 {
			fields[label] = Clean(value.Text())
		}
	})
	get := func(k string) any {
		v, ok := fields[k]
		if !ok {
			return nil
		}
		return Null(v)
	}
	return M{
		"matricola": get("matricola"),
		"nome":      get("nome"),
		"cognome":   get("cognome"),
	}
}

var (
	bollAnnoRe    = regexp.MustCompile(`(\d{4}/\d{4})`)
	bollTipoRe    = regexp.MustCompile(`\(([A-Z][A-Z\s]{2,})\)`)
	bollAaRowRe   = regexp.MustCompile(`^AA\s+(\d{4}/\d{4})`)
	bollIseeRe    = regexp.MustCompile(`(?i)Isee:\s*([^\s<]+)`)
	bollNotaEndRe = regexp.MustCompile(`(?i)\s*\((?:Si ricorda|Nota|Per).*?\)\s*$`)
)

func bollParseIscrizione(doc *goquery.Document) M {
	cell := doc.Find("td.msggenerico").First()
	h3 := cell.Find("h3").First()
	raw := h3.Text()
	if raw == "" {
		raw = cell.Text()
	}
	text := Clean(raw)
	if text == "" {
		return M{"anno": nil, "tipo": nil, "messaggio": nil}
	}
	var anno any
	if m := bollAnnoRe.FindStringSubmatch(text); m != nil {
		anno = m[1]
	}
	var tipo any
	if m := bollTipoRe.FindStringSubmatch(text); m != nil {
		tipo = strings.TrimSpace(m[1])
	}
	parts := strings.Split(text, ":")
	messaggio := strings.TrimSpace(strings.Join(parts[1:], ":"))
	messaggio = bollTipoRe.ReplaceAllString(messaggio, "")
	messaggio = bollNotaEndRe.ReplaceAllString(messaggio, "")
	messaggio = strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(messaggio, " "))
	return M{
		"anno":      anno,
		"tipo":      tipo,
		"messaggio": Null(messaggio),
	}
}

func bollIsAaRow(doc *goquery.Document, tr *goquery.Selection) []string {
	txt := Clean(tr.Text())
	return bollAaRowRe.FindStringSubmatch(txt)
}

func bollIsRataHeader(tr *goquery.Selection) bool {
	txt := strings.ToUpper(Clean(tr.Text()))
	return strings.Contains(txt, "RATA") && strings.Contains(txt, "VOCI DA SALDARE")
}

func bollParseBollettini(doc *goquery.Document, nestedTable *goquery.Selection) []M {
	out := []M{}
	convalidato := regexp.MustCompile(`(?i)Convalidato con pagoPA`).MatchString(nestedTable.Text())
	dettaglio := []string{}

	var primary *goquery.Selection
	nestedTable.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.Find("td.esamipari")
		hasForm := tr.Find("form").Length() > 0
		if primary == nil && (hasForm || cells.Length() >= 5) {
			primary = tr
		}
		tr.Find("td.esamipari div[align='left']").Each(func(_ int, d *goquery.Selection) {
			t := Clean(d.Text())
			if t != "" && strings.Contains(t, ":") {
				dettaglio = append(dettaglio, t)
			}
		})
	})
	if primary == nil {
		return out
	}

	form := primary.Find("form").First()
	var ricevuta any
	if form.Length() > 0 {
		inp := func(name string) any {
			v, ok := form.Find("input[name='" + name + "']").Attr("value")
			if !ok {
				return nil
			}
			return Null(v)
		}
		ricevuta = M{
			"bollettinoId": inp("bollettinoId"),
			"rataId":       inp("rataId"),
			"aa":           inp("AA"),
		}
	}

	cells := primary.Find("td.esamipari")
	numero := strings.TrimSpace(regexp.MustCompile(`\s+`).ReplaceAllString(Clean(cells.Eq(0).Text()), " "))
	var numeroVal any
	if numero != "" {
		numeroVal = numero
	}
	importoRaw := strings.ReplaceAll(Clean(cells.Eq(1).Text()), "*", "")
	out = append(out, M{
		"numero":            numeroVal,
		"importo":           Float(importoRaw),
		"causale":           Null(cells.Eq(2).Text()),
		"dataPagamento":     Date(cells.Eq(3).Text()),
		"iuv":               Null(cells.Eq(4).Text()),
		"dettaglio":         dettaglio,
		"convalidatoPagoPa": convalidato,
		"ricevuta":          ricevuta,
	})
	return out
}

func bollParseAnni(doc *goquery.Document) []M {
	var outer *goquery.Selection
	doc.Find("td.intesta").EachWithBreak(func(_ int, td *goquery.Selection) bool {
		if regexp.MustCompile(`^AA\s+\d{4}/\d{4}`).MatchString(Clean(td.Text())) {
			outer = td.Closest("table")
			if outer.Length() == 0 {
				outer = nil
			}
			return false
		}
		return true
	})
	if outer == nil {
		return []M{}
	}

	anni := []M{}
	var anno M
	var rata M
	var hasAnno bool
	var hasRata bool
	expectRataData := false

	rows := outer.ChildrenFiltered("tbody").ChildrenFiltered("tr")
	if rows.Length() == 0 {
		rows = outer.ChildrenFiltered("tr")
	}
	rows.Each(func(_ int, tr *goquery.Selection) {
		if aa := bollIsAaRow(doc, tr); aa != nil {
			txt := Clean(tr.Text())
			var isee any
			if m := bollIseeRe.FindStringSubmatch(txt); m != nil {
				isee = m[1]
			}
			anno = M{"anno": aa[1], "isee": isee, "rate": []M{}}
			anni = append(anni, anno)
			hasAnno = true
			rata = nil
			hasRata = false
			expectRataData = false
			return
		}
		if !hasAnno {
			return
		}
		if bollIsRataHeader(tr) {
			expectRataData = true
			return
		}
		if expectRataData {
			cells := tr.ChildrenFiltered("td").FilterFunction(func(_ int, td *goquery.Selection) bool {
				return td.HasClass("esamipari")
			})
			if cells.Length() >= 4 {
				rata = M{
					"numero":     Null(cells.Eq(0).Text()),
					"importo":    Float(cells.Eq(1).Text()),
					"scadenza":   Date(cells.Eq(2).Text()),
					"saldato":    regexp.MustCompile(`(?i)^si$`).MatchString(Clean(cells.Eq(3).Text())),
					"bollettini": []M{},
				}
				hasRata = true
				rate, _ := anno["rate"].([]M)
				rate = append(rate, rata)
				anno["rate"] = rate
				expectRataData = false
			}
			return
		}
		nested := tr.Find("table").First()
		if nested.Length() > 0 && hasRata {
			bolls := bollParseBollettini(doc, nested)
			existing, _ := rata["bollettini"].([]M)
			rata["bollettini"] = append(existing, bolls...)
		}
	})

	return anni
}

func bollParseAltri(doc *goquery.Document) []M {
	var h3 *goquery.Selection
	doc.Find("h3").EachWithBreak(func(_ int, el *goquery.Selection) bool {
		if regexp.MustCompile(`(?i)Altre tipologie di bollettino`).MatchString(Clean(el.Text())) {
			h3 = el
			return false
		}
		return true
	})
	if h3 == nil {
		return []M{}
	}
	table := h3.Closest("table").NextFiltered("table")
	if table.Length() == 0 {
		return []M{}
	}

	out := []M{}
	table.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.Find("td")
		if cells.Length() < 7 {
			return
		}
		if cells.FilterFunction(func(_ int, td *goquery.Selection) bool {
			return td.HasClass("intesta")
		}).Length() > 0 {
			return
		}
		form := tr.Find("form").First()
		var ricevuta any
		if form.Length() > 0 {
			inp := func(n string) any {
				v, ok := form.Find("input[name='" + n + "']").Attr("value")
				if !ok {
					return nil
				}
				return Null(v)
			}
			ricevuta = M{
				"bollettinoId": inp("bollettinoId"),
				"rataId":       inp("rataId"),
				"aa":           inp("AA"),
			}
		}
		text := func(n int) string { return Clean(cells.Eq(n).Text()) }
		var aa any
		if m := bollAnnoRe.FindStringSubmatch(text(6)); m != nil {
			aa = m[1]
		}
		out = append(out, M{
			"causale":        Null(text(0)),
			"importo":        Float(text(1)),
			"dataPagamento":  Date(text(2)),
			"pagato":         regexp.MustCompile(`(?i)si`).MatchString(text(3)),
			"annoAccademico": aa,
			"descrizione":    Null(text(7)),
			"iuv":            Null(text(8)),
			"ricevuta":       ricevuta,
		})
	})
	return out
}

func Bollettini(html string) M {
	doc := Load(html)
	return M{
		"studente":        bollParseStudente(doc),
		"iscrizione":      bollParseIscrizione(doc),
		"anni":            bollParseAnni(doc),
		"altriBollettini": bollParseAltri(doc),
	}
}

// ---- Servizi (sStudentiAttivaServizi.jsp) ----

const svcPageBase = "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp"

var (
	svcNumericCode   = regexp.MustCompile(`\b(\d{4,6}(-\d{4,6}){2,4})\b`)
	svcActivationURL = regexp.MustCompile(`(?i)^https?://[^/]+/[^?#]*/[a-f0-9]{16,}`)
	svcMessageCode   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{4,}$`)
	svcMessageParam  = regexp.MustCompile(`[?&]message=([^&]+)`)
	svcRuleSpace     = regexp.MustCompile(`\s+`)
)

func svcBaseURL(base string) *url.URL {
	b, err := url.Parse(base)
	if err != nil {
		return &url.URL{}
	}
	ref, err := url.Parse(svcPageBase)
	if err != nil {
		return b
	}
	return b.ResolveReference(ref)
}

func svcURLPath(u *url.URL) string {
	p := u.EscapedPath()
	if p == "" {
		p = u.Path
	}
	if u.RawQuery != "" {
		return p + "?" + u.RawQuery
	}
	return p
}

func svcPickCode(doc *goquery.Document) any {
	var definitive string
	doc.Find("td").EachWithBreak(func(_ int, td *goquery.Selection) bool {
		t := Clean(td.Text())
		m := svcNumericCode.FindStringSubmatch(t)
		if m == nil || t != m[1] {
			return true
		}
		definitive = t
		return false
	})
	if definitive != "" {
		return definitive
	}

	var best string
	doc.Find("td, b, strong, font[color]").Each(func(_ int, el *goquery.Selection) {
		m := svcNumericCode.FindStringSubmatch(Clean(el.Text()))
		if m == nil || m[1] == "" {
			return
		}
		if best == "" || len(m[1]) > len(best) {
			best = m[1]
		}
	})
	if best != "" {
		return best
	}

	var foundURL string
	doc.Find("a[href]").EachWithBreak(func(_ int, a *goquery.Selection) bool {
		href, ok := a.Attr("href")
		if !ok || href == "" {
			return true
		}
		if svcActivationURL.MatchString(href) {
			foundURL = href
			return false
		}
		return true
	})
	if foundURL != "" {
		return foundURL
	}
	return nil
}

func Code(html string) any {
	return svcPickCode(Load(html))
}

func Codes(html string) []M {
	doc := Load(html)
	sub := []M{}
	doc.Find("ol li a[href], ul li a[href]").Each(func(_ int, a *goquery.Selection) {
		href, _ := a.Attr("href")
		m := svcMessageParam.FindStringSubmatch(href)
		if m == nil {
			return
		}
		value, err := url.PathUnescape(m[1])
		if err != nil {
			value = m[1]
		}
		if !svcMessageCode.MatchString(value) {
			return
		}
		var label any
		if t := Clean(a.Text()); t != "" {
			label = t
		}
		sub = append(sub, M{"label": label, "value": value})
	})
	if len(sub) > 0 {
		return sub
	}
	if one := svcPickCode(doc); one != nil {
		return []M{{"label": nil, "value": one}}
	}
	return []M{}
}

func Azione(html string, baseURL string) any {
	doc := Load(html)
	base := svcBaseURL(baseURL)
	var found any
	doc.Find("input[type=button], button, a[href]").EachWithBreak(func(_ int, el *goquery.Selection) bool {
		val, _ := el.Attr("value")
		if val == "" {
			val = el.Text()
		}
		label := Clean(val)
		if !regexp.MustCompile(`(?i)genera`).MatchString(label) {
			return true
		}
		nav, _ := el.Attr("onclick")
		if nav == "" {
			nav, _ = el.Attr("href")
		}
		var target string
		if m := regexp.MustCompile(`(?i)['"]([^'"]*\?[^'"]*Genera=[^'"]*)['"]`).FindStringSubmatch(nav); m != nil {
			target = m[1]
		} else if href, ok := el.Attr("href"); ok && regexp.MustCompile(`(?i)Genera=`).MatchString(href) {
			target = href
		}
		if target == "" {
			return true
		}
		u, err := url.Parse(target)
		if err != nil {
			return true
		}
		u = base.ResolveReference(u)
		found = M{"label": label, "path": svcURLPath(u)}
		return false
	})
	return found
}

func GeneratedCode(html string) any {
	doc := Load(html)
	text := Clean(doc.Find("body").Text())
	m := regexp.MustCompile(`(?i)tuo codice[^A-Za-z0-9]*([A-Za-z0-9]{4,})`).FindStringSubmatch(text)
	if m == nil {
		return nil
	}
	return m[1]
}

func Servizi(html string, baseURL string) M {
	doc := Load(html)
	base := svcBaseURL(baseURL)
	out := []M{}

	list := doc.Find("td.msggenerico ol").First()
	if list.Length() == 0 {
		list = doc.Find("ol").First()
	}
	if list.Length() == 0 {
		list = doc.Find("ul").First()
	}
	if list.Length() == 0 {
		return M{"servizi": out}
	}

	list.ChildrenFiltered("li").Each(func(_ int, li *goquery.Selection) {
		anchor := li.Find("a").First()
		nome := Clean(anchor.Text())
		if nome == "" {
			return
		}

		var path any
		codes := []M{}
		if href, ok := anchor.Attr("href"); ok && href != "" {
			u, err := url.Parse(href)
			if err == nil {
				u = base.ResolveReference(u)
				path = svcURLPath(u)
				message := u.Query().Get("message")
				if message != "" && svcMessageCode.MatchString(message) {
					codes = append(codes, M{"label": nil, "value": message})
				}
			}
		}

		iTexts := []string{}
		var infoLink any
		li.Find("i").Each(func(_ int, i *goquery.Selection) {
			i.Find("a").Each(func(_ int, a *goquery.Selection) {
				aHref, ok := a.Attr("href")
				if !ok || aHref == "" {
					return
				}
				u, err := url.Parse(aHref)
				if err != nil {
					return
				}
				u = base.ResolveReference(u)
				if u.Scheme == "http" || u.Scheme == "https" {
					infoLink = u.String()
				}
			})
			if t := Clean(i.Text()); t != "" {
				iTexts = append(iTexts, t)
			}
		})
		var descrizione any
		if len(iTexts) > 0 {
			descrizione = Null(strings.Join(iTexts, " — "))
		}

		out = append(out, M{
			"nome":        nome,
			"descrizione": descrizione,
			"path":        path,
			"codes":       codes,
			"azione":      nil,
			"infoLink":    infoLink,
		})
	})

	return M{"servizi": out}
}

// ---- Certificati (stampaCertificati/preIndexCertificati.jsp) ----

func certParseStudente(doc *goquery.Document) M {
	fields := map[string]string{}
	doc.Find("td.text").Each(func(_ int, td *goquery.Selection) {
		label := strings.ToLower(Clean(td.Text()))
		value := td.NextAllFiltered("td.dati").First()
		if label != "" && value.Length() > 0 {
			fields[label] = Clean(value.Text())
		}
	})
	get := func(k string) any {
		v, ok := fields[k]
		if !ok {
			return nil
		}
		return Null(v)
	}
	return M{
		"cognome":        get("cognome"),
		"nome":           get("nome"),
		"matricola":      get("matricola"),
		"corso":          get("corso"),
		"tipologiaCorso": get("tipologia corso"),
		"codiceCorso":    get("codice corso"),
	}
}

func certParseLista(doc *goquery.Document) []M {
	out := []M{}
	doc.Find("ul li a, ol li a").Each(func(_ int, a *goquery.Selection) {
		nome := Clean(a.Text())
		href, _ := a.Attr("href")
		if nome == "" {
			return
		}
		if !regexp.MustCompile(`(?i)cert`).MatchString(href) && !regexp.MustCompile(`(?i)cert`).MatchString(nome) {
			return
		}
		parts := strings.Split(href, "?")
		path := parts[0]
		var pathVal any
		if path != "" {
			pathVal = path
		}
		parametri := map[string]string{}
		if len(parts) > 1 && parts[1] != "" {
			if values, err := url.ParseQuery(parts[1]); err == nil {
				for k, vs := range values {
					if len(vs) > 0 {
						parametri[k] = vs[len(vs)-1]
					}
				}
			}
		}
		out = append(out, M{
			"nome":      nome,
			"path":      pathVal,
			"parametri": parametri,
		})
	})
	return out
}

func certParseLimite(doc *goquery.Document) any {
	var note any
	doc.Find("td.text").EachWithBreak(func(_ int, td *goquery.Selection) bool {
		if note != nil {
			return false
		}
		t := Clean(td.Text())
		if regexp.MustCompile(`(?i)attenzione`).MatchString(t) && regexp.MustCompile(`(?i)certificat`).MatchString(t) {
			note = Breaks(td)
			return false
		}
		return true
	})
	return note
}

func Certificati(html string) M {
	doc := Load(html)
	return M{
		"studente":    certParseStudente(doc),
		"certificati": certParseLista(doc),
		"limiteNote":  certParseLimite(doc),
	}
}

// ---- ISEE-U (autorizzazione.jsp) ----

func Isee(html string) M {
	doc := Load(html)
	autorizzazioni := []M{}
	doc.Find("tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.ChildrenFiltered("td.esamidispari, td.esamipari")
		if cells.Length() < 8 {
			return
		}
		at := func(i int) string { return Clean(cells.Eq(i).Text()) }
		m := regexp.MustCompile(`^(\d{4}/\d{4})$`).FindStringSubmatch(at(0))
		if m == nil {
			return
		}
		autorizzazioni = append(autorizzazioni, M{
			"annoAccademico":     m[1],
			"autorizzazione":     Null(at(1)),
			"dataAutorizzazione": Null(at(2)),
			"stato":              Null(at(3)),
			"ultimoAccessoInps":  Null(at(4)),
			"erroreInps":         Null(at(5)),
			"dataElaborazione":   Null(at(6)),
			"protocollo":         Null(at(7)),
		})
	})
	return M{"autorizzazioni": autorizzazioni}
}
