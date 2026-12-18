package insights

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Pure filter + summary helpers over an exam record, matching the
// /carriera/esami route wiring in routes.ts and getEsami in api.ts. AND across
// fields; OR within the stato set.

type esamiFilter struct {
	nome      string
	ssd       string
	aa        string
	stato     map[string]bool
	isPartial *bool
	cfuMin    *float64
	cfuMax    *float64
}

var validStato = map[string]bool{
	"superato":     true,
	"in_corso":     true,
	"non_superato": true,
	"idoneo":       true,
}

var leadingIntRe = regexp.MustCompile(`^[+-]?\d+`)

func parseStatoFilter(value string) map[string]bool {
	if value == "" {
		return nil
	}
	set := make(map[string]bool)
	for _, part := range strings.Split(value, ",") {
		s := strings.TrimSpace(part)
		if validStato[s] {
			set[s] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

func parseBoolQuery(value string) (bool, bool) {
	switch value {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	}
	return false, false
}

// jsParseInt10 mirrors Number.parseInt(value, 10) + Number.isFinite.
func jsParseInt10(value string) (float64, bool) {
	s := strings.TrimLeftFunc(value, unicode.IsSpace)
	m := leadingIntRe.FindString(s)
	if m == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(m, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

func filterEsami(esami []M, f esamiFilter) []M {
	nome := strings.ToLower(f.nome)
	ssd := strings.ToLower(f.ssd)
	out := make([]M, 0, len(esami))
	for _, e := range esami {
		if nome != "" && !strings.Contains(strings.ToLower(getStr(e, "nome")), nome) {
			continue
		}
		if ssd != "" && !strings.Contains(strings.ToLower(getStr(e, "ssd")), ssd) {
			continue
		}
		if f.aa != "" && getStr(e, "annoAccademico") != f.aa {
			continue
		}
		if f.stato != nil && !f.stato[getStr(e, "stato")] {
			continue
		}
		if f.isPartial != nil {
			val, ok := getBoolOpt(e, "isPartial")
			if !ok || val != *f.isPartial {
				continue
			}
		}
		if f.cfuMin != nil {
			cfu, ok := getNum(e, "cfu")
			if !ok || cfu < *f.cfuMin {
				continue
			}
		}
		if f.cfuMax != nil {
			cfu, ok := getNum(e, "cfu")
			if !ok || cfu > *f.cfuMax {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func summarizeEsami(esami []M) M {
	countStato := func(stato string) float64 {
		n := 0
		for _, e := range esami {
			if getStr(e, "stato") == stato {
				n++
			}
		}
		return float64(n)
	}

	var cfuTotali, cfuSuperati float64
	for _, e := range esami {
		cfu := getNumOr(e, "cfu", 0)
		cfuTotali += cfu
		stato := getStr(e, "stato")
		if stato == "superato" || stato == "idoneo" {
			cfuSuperati += cfu
		}
	}

	trentesimi := make([]float64, 0)
	for _, e := range esami {
		voto := mapField(e, "voto")
		if voto != nil && getStr(voto, "tipo") == "trentesimi" {
			if v, ok := getNum(voto, "valore"); ok {
				trentesimi = append(trentesimi, v)
			}
		}
	}
	var cfuMedia any
	if len(trentesimi) > 0 {
		var sum float64
		for _, v := range trentesimi {
			sum += v
		}
		cfuMedia = round(sum/float64(len(trentesimi)), 2)
	}

	seenAA := make(map[string]bool)
	anni := make([]string, 0)
	for _, e := range esami {
		if a, ok := getOptStr(e, "annoAccademico"); ok && a != "" && !seenAA[a] {
			seenAA[a] = true
			anni = append(anni, a)
		}
	}
	sort.Strings(anni)

	return M{
		"totale":         float64(len(esami)),
		"superati":       countStato("superato"),
		"inCorso":        countStato("in_corso"),
		"nonSuperati":    countStato("non_superato"),
		"idonei":         countStato("idoneo"),
		"cfuTotali":      cfuTotali,
		"cfuSuperati":    cfuSuperati,
		"cfuMedia":       cfuMedia,
		"anniAccademici": anni,
	}
}

// Esami returns the EsamiResponse of GET /carriera/esami: filtered exams plus
// their summary, with query params parsed exactly as routes.ts does (nome,
// ssd, aa, stato, partial, cfuMin, cfuMax).
func Esami(carriera M, query url.Values) M {
	f := esamiFilter{
		nome:  query.Get("nome"),
		ssd:   query.Get("ssd"),
		aa:    query.Get("aa"),
		stato: parseStatoFilter(query.Get("stato")),
	}
	if v, ok := parseBoolQuery(query.Get("partial")); ok {
		f.isPartial = &v
	}
	if v, ok := jsParseInt10(query.Get("cfuMin")); ok {
		f.cfuMin = &v
	}
	if v, ok := jsParseInt10(query.Get("cfuMax")); ok {
		f.cfuMax = &v
	}
	esami := sliceField(carriera, "esami")
	if esami == nil {
		esami = make([]M, 0)
	}
	filtered := filterEsami(esami, f)
	return M{
		"esami":   filtered,
		"summary": summarizeEsami(filtered),
	}
}
