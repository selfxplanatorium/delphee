package insights

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Career analysis built only from data Delphee already reads: the exam record
// (carriera), the study plan (piano, from the GOMP PDF), bookings, fees, ISEE,
// and the profile. Pure functions, no I/O: the API gathers the inputs.

type insightsInput struct {
	carriera     M
	piano        M
	prenotazioni M
	tasse        M
	anagrafica   M
	isee         M
	oggi         string
}

var ungradedTAF = map[string]bool{"E": true, "F": true, "S": true}

var aaImmRe = regexp.MustCompile(`^\d{4}/\d{4}$`)
var cicloUnicoRe = regexp.MustCompile(`(?i)ciclo unico`)
var magistraleRe = regexp.MustCompile(`(?i)magistrale|specialistica`)
var aSceltaRe = regexp.MustCompile(`(?i)a scelta`)
var approvatRe = regexp.MustCompile(`(?i)approvat`)
var attesaRe = regexp.MustCompile(`(?i)attesa`)
var ultimaModificaRe = regexp.MustCompile(`^(\d{2})/(\d{2})/(\d{4})`)

func isGraded(e M) bool {
	if getStr(e, "stato") != "superato" {
		return false
	}
	voto := mapField(e, "voto")
	if voto == nil || getStr(voto, "tipo") != "trentesimi" {
		return false
	}
	if getBool(e, "isPartial") {
		return false
	}
	return getNumOr(e, "cfu", 0) > 0
}

func counts(e M) bool {
	stato := getStr(e, "stato")
	return stato == "superato" || stato == "idoneo"
}

func durataNormale(in insightsInput) int {
	var maxAnno float64
	found := false
	for _, e := range sliceField(in.piano, "esami") {
		n := jsNumber(raw(e, "annoCorso"))
		if !math.IsNaN(n) && n > 0 {
			if !found || n > maxAnno {
				maxAnno = n
				found = true
			}
		}
	}
	if found {
		return int(maxAnno)
	}
	tipo := getStr(in.anagrafica, "tipologiaCorso")
	if cicloUnicoRe.MatchString(tipo) {
		return 5
	}
	if magistraleRe.MatchString(tipo) {
		return 2
	}
	return 3
}

func mediaCarriera(esami []M) M {
	graded := make([]M, 0)
	for _, e := range esami {
		if isGraded(e) {
			graded = append(graded, e)
		}
	}
	sort.SliceStable(graded, func(i, j int) bool {
		return cmpLocale(getStr(graded[i], "data"), getStr(graded[j], "data")) < 0
	})

	var somma, cfu float64
	andamento := make([]M, 0)
	for _, e := range graded {
		voto := mapField(e, "voto")
		valore, _ := getNum(voto, "valore")
		cfuE := getNumOr(e, "cfu", 0)
		somma += valore * cfuE
		cfu += cfuE
		if data := getStr(e, "data"); data != "" {
			andamento = append(andamento, M{
				"data":          data,
				"nome":          getStr(e, "nome"),
				"voto":          valore,
				"lode":          getBool(voto, "lode"),
				"cfu":           cfuE,
				"mediaCumulata": round(somma/cfu, 2),
			})
		}
	}

	var ponderata, aritmetica any
	if cfu != 0 {
		ponderata = round(somma/cfu, 2)
	}
	if len(graded) > 0 {
		var sumVoti float64
		for _, e := range graded {
			v, _ := getNum(mapField(e, "voto"), "valore")
			sumVoti += v
		}
		aritmetica = round(sumVoti/float64(len(graded)), 2)
	}

	distribuzione := make([]M, 0, 14)
	for i := 0; i < 13; i++ {
		voto := strconv.Itoa(18 + i)
		count := 0
		for _, e := range graded {
			v := mapField(e, "voto")
			lode := getBool(v, "lode")
			val, _ := getNum(v, "valore")
			if !lode && jsNumberString(val) == voto {
				count++
			}
		}
		distribuzione = append(distribuzione, M{"voto": voto, "esami": float64(count)})
	}
	count30L := 0
	for _, e := range graded {
		if getBool(mapField(e, "voto"), "lode") {
			count30L++
		}
	}
	distribuzione = append(distribuzione, M{"voto": "30L", "esami": float64(count30L)})

	var baseLaurea any
	if cfu != 0 {
		baseLaurea = round(((somma/cfu)*110)/30, 2)
	}
	var ponderataOut any
	if cfu != 0 {
		ponderataOut = ponderata
	}
	return M{
		"ponderata":     ponderataOut,
		"aritmetica":    aritmetica,
		"baseLaurea":    baseLaurea,
		"sommaVotiCfu":  somma,
		"cfuConVoto":    cfu,
		"distribuzione": distribuzione,
		"andamento":     andamento,
	}
}

func cfuCumulati(esami []M) []M {
	filtered := make([]M, 0)
	for _, e := range esami {
		if counts(e) && getStr(e, "data") != "" && getNumOr(e, "cfu", 0) > 0 {
			filtered = append(filtered, e)
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return getStr(filtered[i], "data") < getStr(filtered[j], "data")
	})
	out := make([]M, 0, len(filtered))
	var tot float64
	for _, e := range filtered {
		tot += getNumOr(e, "cfu", 0)
		out = append(out, M{"data": getStr(e, "data"), "cfu": tot})
	}
	return out
}

func perAnno(esami []M) []M {
	type annoTot struct {
		cfu   float64
		esami float64
	}
	m := make(map[string]*annoTot)
	order := make([]string, 0)
	for _, e := range esami {
		if !counts(e) || getStr(e, "data") == "" || getNumOr(e, "cfu", 0) == 0 {
			continue
		}
		aa := aaOf(getStr(e, "data"))
		cur, ok := m[aa]
		if !ok {
			cur = &annoTot{}
			m[aa] = cur
			order = append(order, aa)
		}
		cur.cfu += getNumOr(e, "cfu", 0)
		cur.esami++
	}
	sort.SliceStable(order, func(i, j int) bool {
		return cmpLocale(order[i], order[j]) < 0
	})
	out := make([]M, 0, len(order))
	for _, aa := range order {
		v := m[aa]
		out = append(out, M{"aa": aa, "cfu": v.cfu, "esami": v.esami})
	}
	return out
}

func progresso(in insightsInput, durata int) M {
	var cfuAcquisiti float64
	for _, e := range sliceField(in.carriera, "esami") {
		if counts(e) {
			cfuAcquisiti += getNumOr(e, "cfu", 0)
		}
	}
	pianoEsami := sliceField(in.piano, "esami")
	totaliDaPiano := len(pianoEsami) > 0
	var cfuTotali float64
	if totaliDaPiano {
		for _, e := range pianoEsami {
			cfuTotali += getNumOr(e, "cfu", 0)
		}
	} else {
		cfuTotali = float64(durata * 60)
	}
	esamiMancanti := make([]M, 0)
	for _, e := range pianoEsami {
		if getStr(e, "stato") != "superato" {
			esamiMancanti = append(esamiMancanti, e)
		}
	}
	var cfuMancanti float64
	if totaliDaPiano {
		for _, e := range esamiMancanti {
			cfuMancanti += getNumOr(e, "cfu", 0)
		}
	} else {
		cfuMancanti = math.Max(0, cfuTotali-cfuAcquisiti)
	}
	return M{
		"cfuAcquisiti":  cfuAcquisiti,
		"cfuTotali":     cfuTotali,
		"totaliDaPiano": totaliDaPiano,
		"cfuMancanti":   cfuMancanti,
		"esamiMancanti": esamiMancanti,
	}
}

func previsione(in insightsInput, durata int, prog M) M {
	var aaImm any
	rawAA := getStr(in.anagrafica, "aaImmatricolazione")
	if aaImmRe.MatchString(rawAA) {
		aaImm = rawAA
	}
	var startYear int
	hasStart := false
	if s, ok := aaImm.(string); ok && s != "" {
		n, err := strconv.Atoi(s[:4])
		if err == nil {
			startYear = n
			hasStart = startYear != 0
		}
	}
	var ultimoAa, scadenza any
	if hasStart {
		ultimoAa = fmt.Sprintf("%d/%d", startYear+durata-1, startYear+durata)
		scadenza = fmt.Sprintf("%d-03-31", startYear+durata+1)
	}
	oggi := in.oggi
	var elapsedPtr *float64
	if hasStart {
		startDate := fmt.Sprintf("%d-10-01", startYear)
		elapsed := float64(parseDateMillis(oggi)-parseDateMillis(startDate)) / (365.25 * float64(dayMillis))
		elapsedPtr = &elapsed
	}
	var ritmoMedio any
	if elapsedPtr != nil && *elapsedPtr != 0 && *elapsedPtr > 0.25 {
		cfuAcq, _ := getNum(prog, "cfuAcquisiti")
		ritmoMedio = round(cfuAcq / *elapsedPtr, 1)
	}
	yearAgo := addDays(oggi, -365)
	var ritmoRecente float64
	for _, e := range sliceField(in.carriera, "esami") {
		if !counts(e) {
			continue
		}
		data := getStr(e, "data")
		if data != "" && data > yearAgo && data <= oggi {
			ritmoRecente += getNumOr(e, "cfu", 0)
		}
	}
	var ritmoUsato any
	if ritmoRecente > 0 {
		ritmoUsato = ritmoRecente
	} else if rm, ok := ritmoMedio.(float64); ok && rm > 0 {
		ritmoUsato = rm
	}
	cfuMancanti, _ := getNum(prog, "cfuMancanti")
	var dataStimata any
	if cfuMancanti == 0 {
		dataStimata = oggi
	} else if ru, ok := ritmoUsato.(float64); ok && ru != 0 {
		days := int(math.Ceil((cfuMancanti / ru) * 365.25))
		dataStimata = addDays(oggi, days)
	}
	var aaStimato any
	if ds, ok := dataStimata.(string); ok && ds != "" {
		aaStimato = aaOf(ds)
	}
	var inCorso any
	if ds, ok := dataStimata.(string); ok && ds != "" {
		if sc, ok := scadenza.(string); ok && sc != "" {
			inCorso = ds <= sc
		}
	}
	var anniScadenzaPtr *float64
	if sc, ok := scadenza.(string); ok && sc != "" {
		v := float64(parseDateMillis(sc)-parseDateMillis(oggi)) / (365.25 * float64(dayMillis))
		anniScadenzaPtr = &v
	}
	var cfuAnnoNecessari any
	if anniScadenzaPtr != nil && *anniScadenzaPtr > 0 {
		cfuAnnoNecessari = round(cfuMancanti / *anniScadenzaPtr, 1)
	}
	return M{
		"aaImmatricolazione": aaImm,
		"durataAnni":         float64(durata),
		"ultimoAaInCorso":    ultimoAa,
		"scadenzaInCorso":    scadenza,
		"ritmoMedio":         ritmoMedio,
		"ritmoRecente":       ritmoRecente,
		"ritmoUsato":         ritmoUsato,
		"dataStimata":        dataStimata,
		"aaStimato":          aaStimato,
		"inCorso":            inCorso,
		"cfuAnnoNecessari":   cfuAnnoNecessari,
		"cfuCumulati":        cfuCumulati(sliceField(in.carriera, "esami")),
	}
}

func obiettivo(prog M) M {
	var graded []M
	for _, e := range asSlice(raw(prog, "esamiMancanti")) {
		if getNumOr(e, "cfu", 0) > 0 && !ungradedTAF[getStr(e, "taf")] {
			graded = append(graded, e)
		}
	}
	var cfuDaValutare float64
	for _, e := range graded {
		cfuDaValutare += getNumOr(e, "cfu", 0)
	}
	esami := make([]M, 0, len(graded))
	for _, e := range graded {
		cfu := getNumOr(e, "cfu", 0)
		var peso float64
		if cfuDaValutare != 0 {
			peso = round(cfu/cfuDaValutare, 3)
		}
		var codice any
		if c, ok := getOptStr(e, "codice"); ok {
			codice = c
		}
		esami = append(esami, M{
			"codice": codice,
			"nome":   getStr(e, "nome"),
			"cfu":    cfu,
			"peso":   peso,
		})
	}
	sort.SliceStable(esami, func(i, j int) bool {
		ci, _ := getNum(esami[i], "cfu")
		cj, _ := getNum(esami[j], "cfu")
		if ci != cj {
			return cj < ci
		}
		return cmpLocale(getStr(esami[i], "nome"), getStr(esami[j], "nome")) < 0
	})
	return M{
		"cfuDaValutare": cfuDaValutare,
		"esami":         esami,
	}
}

func tentativi(in insightsInput) []M {
	byVerbale := make(map[string]M)
	for _, e := range sliceField(in.carriera, "esami") {
		if v, ok := getOptStr(e, "verbale"); ok && v != "" {
			byVerbale[v] = e
		}
	}
	usedVerbali := make(map[string]bool)
	storie := make([]M, 0)
	index := make(map[string]int)
	storia := func(codice, nome string) M {
		if i, ok := index[codice]; ok {
			return storie[i]
		}
		s := M{
			"codice":     codice,
			"nome":       nome,
			"tentativi":  make([]M, 0),
			"superatoAl": nil,
		}
		index[codice] = len(storie)
		storie = append(storie, s)
		return s
	}
	esito := func(e M) string {
		if counts(e) {
			return "superato"
		}
		if getStr(e, "stato") == "non_superato" {
			return "non_superato"
		}
		return "senza_esito"
	}

	for _, p := range sliceField(in.prenotazioni, "prenotazioni") {
		codice := getStr(p, "codice")
		if codice == "" {
			continue
		}
		var rec M
		if v := getStr(p, "verbale"); v != "" {
			rec = byVerbale[v]
		}
		if rec != nil {
			if rv, ok := getOptStr(rec, "verbale"); ok && rv != "" {
				usedVerbali[rv] = true
			}
		}
		nome := ""
		if rec != nil {
			if rn, ok := getOptStr(rec, "nome"); ok {
				nome = rn
			}
		}
		if rec == nil || !func() bool { _, ok := getOptStr(rec, "nome"); return ok }() {
			base := codice
			if ins, ok := getOptStr(p, "insegnamento"); ok {
				base = ins
			}
			nome = cleanName(base)
		}
		s := storia(codice, nome)
		data := getStr(p, "dataEsame")
		var esitoT string
		if rec != nil {
			esitoT = esito(rec)
		} else if data != "" && data >= in.oggi {
			esitoT = "in_programma"
		} else {
			esitoT = "senza_esito"
		}
		var voto any
		if rec != nil {
			if vl, ok := getOptStr(rec, "votoLabel"); ok {
				voto = vl
			}
		}
		var dataVal any
		if d, ok := getOptStr(p, "dataEsame"); ok {
			dataVal = d
		}
		s["tentativi"] = append(asSlice(raw(s, "tentativi")), M{
			"data":      dataVal,
			"esito":     esitoT,
			"voto":      voto,
			"prenotato": true,
		})
	}

	for _, e := range sliceField(in.carriera, "esami") {
		codice := getStr(e, "codice")
		if codice == "" {
			continue
		}
		if v, ok := getOptStr(e, "verbale"); ok && v != "" && usedVerbali[v] {
			continue
		}
		if getStr(e, "stato") == "in_corso" {
			continue
		}
		s := storia(codice, getStr(e, "nome"))
		var dataVal any
		if d, ok := getOptStr(e, "data"); ok {
			dataVal = d
		}
		var voto any
		if vl, ok := getOptStr(e, "votoLabel"); ok {
			voto = vl
		}
		s["tentativi"] = append(asSlice(raw(s, "tentativi")), M{
			"data":      dataVal,
			"esito":     esito(e),
			"voto":      voto,
			"prenotato": false,
		})
	}

	for _, s := range storie {
		ts := asSlice(raw(s, "tentativi"))
		sort.SliceStable(ts, func(i, j int) bool {
			return cmpLocale(getStr(ts[i], "data"), getStr(ts[j], "data")) < 0
		})
		s["tentativi"] = ts
		superatoAl := any(nil)
		for i, t := range ts {
			if getStr(t, "esito") == "superato" {
				superatoAl = float64(i + 1)
				break
			}
		}
		s["superatoAl"] = superatoAl
	}
	done := func(s M) int {
		n := 0
		for _, t := range asSlice(raw(s, "tentativi")) {
			if getStr(t, "esito") != "in_programma" {
				n++
			}
		}
		return n
	}
	sort.SliceStable(storie, func(i, j int) bool {
		di, dj := done(storie[i]), done(storie[j])
		if di != dj {
			return di > dj
		}
		return cmpLocale(getStr(storie[i], "nome"), getStr(storie[j], "nome")) < 0
	})
	return storie
}

func timeline(in insightsInput, storie []M) []M {
	out := make([]M, 0)
	aaImm := ""
	if s, ok := getOptStr(in.anagrafica, "aaImmatricolazione"); ok {
		aaImm = s
	}
	if aaImm != "" {
		var dettaglio any
		if s, ok := getOptStr(in.anagrafica, "corso"); ok {
			dettaglio = s
		}
		out = append(out, M{
			"data":      nil,
			"aa":        aaImm,
			"tipo":      "immatricolazione",
			"titolo":    "Immatricolazione",
			"dettaglio": dettaglio,
		})
	}
	for _, e := range sliceField(in.carriera, "esami") {
		data := getStr(e, "data")
		if data == "" || getStr(e, "stato") == "in_corso" {
			continue
		}
		passed := counts(e)
		var dettaglio any
		if passed {
			parts := make([]string, 0, 2)
			if vl, ok := getOptStr(e, "votoLabel"); ok && vl != "" {
				parts = append(parts, vl)
			}
			if cfu, ok := getNum(e, "cfu"); ok && cfu != 0 {
				parts = append(parts, jsNumberString(cfu)+" CFU")
			}
			dettaglio = strings.Join(parts, " · ")
		} else {
			dettaglio = "Non superato"
		}
		tipo := "fallito"
		if passed {
			tipo = "esame"
		}
		out = append(out, M{
			"data":      data,
			"aa":        aaOf(data),
			"tipo":      tipo,
			"titolo":    getStr(e, "nome"),
			"dettaglio": dettaglio,
		})
	}
	for _, s := range storie {
		for _, t := range asSlice(raw(s, "tentativi")) {
			if getStr(t, "esito") == "senza_esito" && getBool(t, "prenotato") && getStr(t, "data") != "" {
				data := getStr(t, "data")
				out = append(out, M{
					"data":      data,
					"aa":        aaOf(data),
					"tipo":      "assenza",
					"titolo":    getStr(s, "nome"),
					"dettaglio": "Prenotato, nessun esito",
				})
			}
		}
	}
	for _, anno := range sliceField(in.tasse, "anni") {
		for _, r := range sliceField(anno, "rate") {
			for _, b := range sliceField(r, "bollettini") {
				data := getStr(b, "dataPagamento")
				importo := getNumOr(b, "importo", 0)
				if data != "" && importo > 0 {
					titolo := strings.Replace(fmt.Sprintf("Rata %s pagata", getStrOr(r, "numero", "")), "  ", " ", 1)
					out = append(out, M{
						"data":      data,
						"aa":        aaOf(data),
						"tipo":      "tassa",
						"titolo":    titolo,
						"dettaglio": fmt.Sprintf("%s € · AA %s", fixed2(importo), getStr(anno, "anno")),
					})
				}
			}
		}
	}
	for _, p := range sliceField(in.piano, "piani") {
		um := getStr(p, "ultimaModifica")
		d := ultimaModificaRe.FindStringSubmatch(um)
		if d == nil {
			continue
		}
		data := fmt.Sprintf("%s-%s-%s", d[3], d[2], d[1])
		titolo := strings.TrimSpace(fmt.Sprintf("Piano di studi %s", getStrOr(p, "aa", "")))
		var dettaglio any
		if s, ok := getOptStr(p, "status"); ok {
			dettaglio = s
		}
		out = append(out, M{
			"data":      data,
			"aa":        aaOf(data),
			"tipo":      "piano",
			"titolo":    titolo,
			"dettaglio": dettaglio,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		return cmpLocale(getStr(out[i], "data"), getStr(out[j], "data")) < 0
	})
	return out
}

func checklist(in insightsInput, prog M) []M {
	out := make([]M, 0)
	pianoEsami := sliceField(in.piano, "esami")
	esamiMancanti := asSlice(raw(prog, "esamiMancanti"))
	esami := make([]M, 0)
	for _, e := range esamiMancanti {
		if !ungradedTAF[getStr(e, "taf")] {
			esami = append(esami, e)
		}
	}
	if len(pianoEsami) > 0 {
		stato := "ok"
		dettaglio := "Tutti superati"
		if len(esami) > 0 {
			stato = "da_fare"
			var cfu float64
			for _, e := range esami {
				cfu += getNumOr(e, "cfu", 0)
			}
			dettaglio = fmt.Sprintf("%d da sostenere, %s CFU", len(esami), jsNumberString(cfu))
		}
		out = append(out, M{
			"voce":      "Esami del piano",
			"stato":     stato,
			"dettaglio": dettaglio,
		})
		for _, e := range pianoEsami {
			if !ungradedTAF[getStr(e, "taf")] {
				continue
			}
			voce := cleanName(getStr(e, "nome"))
			voce = strings.ToLower(voce)
			if voce != "" {
				r, size := utf8.DecodeRuneInString(voce)
				voce = string(unicode.ToUpper(r)) + voce[size:]
			}
			stato := "da_fare"
			suffix := ""
			if getStr(e, "stato") == "superato" {
				stato = "ok"
				suffix = " · registrato"
			}
			cfuLabel := "—"
			if cfu, ok := getNum(e, "cfu"); ok {
				cfuLabel = jsNumberString(cfu)
			}
			out = append(out, M{
				"voce":      voce,
				"stato":     stato,
				"dettaglio": fmt.Sprintf("%s CFU%s", cfuLabel, suffix),
			})
		}
	} else {
		out = append(out, M{
			"voce":      "Esami del piano",
			"stato":     "info",
			"dettaglio": "Piano di studi non disponibile: impossibile elencare gli esami mancanti",
		})
	}

	piani := sliceField(in.piano, "piani")
	if len(piani) > 0 && piani[0] != nil {
		piano := piani[0]
		status := getStr(piano, "status")
		stato := "da_fare"
		if approvatRe.MatchString(status) {
			stato = "ok"
		} else if attesaRe.MatchString(status) {
			stato = "attenzione"
		}
		out = append(out, M{
			"voce":      "Piano di studi",
			"stato":     stato,
			"dettaglio": fmt.Sprintf("%s · %s", getStrOr(piano, "aa", ""), getStrOr(piano, "status", "stato sconosciuto")),
		})
	}

	if in.tasse != nil {
		unpaid := 0
		for _, a := range sliceField(in.tasse, "anni") {
			for _, r := range sliceField(a, "rate") {
				if !getBool(r, "saldato") && getNumOr(r, "importo", 0) > 0 {
					unpaid++
				}
			}
		}
		stato := "ok"
		dettaglio := "Nessuna rata da pagare"
		if unpaid > 0 {
			stato = "attenzione"
			dettaglio = fmt.Sprintf("%d rate da pagare. Per laurearsi tutte le rate dell'anno di iscrizione devono essere pagate.", unpaid)
		}
		out = append(out, M{
			"voce":      "Tasse",
			"stato":     stato,
			"dettaglio": dettaglio,
		})
	}

	if in.isee != nil {
		autorizzazioni := sliceField(in.isee, "autorizzazioni")
		var last M
		if len(autorizzazioni) > 0 {
			last = autorizzazioni[0]
		}
		stato := "info"
		dettaglio := "Nessuna autorizzazione INPS registrata"
		if last != nil {
			stato = "ok"
			statoIsee := "presentata"
			if s, ok := getOptStr(last, "stato"); ok {
				statoIsee = s
			} else if a, ok := getOptStr(last, "autorizzazione"); ok {
				statoIsee = a
			}
			dettaglio = fmt.Sprintf("%s: %s", jsTemplate(raw(last, "annoAccademico")), statoIsee)
		}
		out = append(out, M{
			"voce":      "ISEE-U",
			"stato":     stato,
			"dettaglio": dettaglio,
		})
	}

	oggi := in.oggi
	dicembre := oggi
	if len(oggi) >= 4 {
		dicembre = oggi[:4] + "-12-31"
	}
	extra := ""
	if oggi <= dicembre {
		month := 0
		if len(oggi) >= 7 {
			month, _ = strconv.Atoi(oggi[5:7])
		}
		if month >= 9 {
			giorni := int(math.Round(float64(parseDateMillis(dicembre)-parseDateMillis(oggi)) / float64(dayMillis)))
			extra = fmt.Sprintf(" (tra %d giorni)", giorni)
		}
	}
	out = append(out, M{
		"voce":      "Domanda cautelativa",
		"stato":     "info",
		"dettaglio": fmt.Sprintf("Se ti laurei entro la sessione invernale dell'anno in cui sei iscritto, puoi rinviare le rate presentando la domanda cautelativa entro il 31 dicembre%s.", extra),
	})
	out = append(out, M{
		"voce":      "Domanda di laurea",
		"stato":     "info",
		"dettaglio": "Servono la dichiarazione di assegnazione della tesi firmata dal relatore, la domanda online con il bollettino pagato e il questionario AlmaLaurea compilato prima della convalida.",
	})
	return out
}

func gruppiScelta(piano M) []M {
	out := make([]M, 0)
	index := make(map[string]int)
	for _, e := range sliceField(piano, "esami") {
		gruppo := getStr(e, "gruppo")
		if gruppo == "" || !aSceltaRe.MatchString(gruppo) {
			continue
		}
		i, ok := index[gruppo]
		if !ok {
			g := M{
				"gruppo": gruppo,
				"anno":   nil,
				"esami":  make([]M, 0),
			}
			if anno, present := getOptStr(e, "annoCorso"); present {
				g["anno"] = anno
			}
			index[gruppo] = len(out)
			out = append(out, g)
			i = len(out) - 1
		}
		g := out[i]
		var codice any
		if c, ok := getOptStr(e, "codice"); ok {
			codice = c
		}
		var cfu any
		if c, ok := getNum(e, "cfu"); ok {
			cfu = c
		}
		g["esami"] = append(asSlice(raw(g, "esami")), M{
			"codice": codice,
			"nome":   getStr(e, "nome"),
			"cfu":    cfu,
			"stato":  getStr(e, "stato"),
		})
	}
	return out
}

func buildInsights(in insightsInput) M {
	durata := durataNormale(in)
	prog := progresso(in, durata)
	storie := tentativi(in)
	esami := sliceField(in.carriera, "esami")
	return M{
		"oggi":         in.oggi,
		"progresso":    prog,
		"media":        mediaCarriera(esami),
		"perAnno":      perAnno(esami),
		"previsione":   previsione(in, durata, prog),
		"obiettivo":    obiettivo(prog),
		"tentativi":    storie,
		"timeline":     timeline(in, storie),
		"checklist":    checklist(in, prog),
		"gruppiScelta": gruppiScelta(in.piano),
	}
}

// BuildFull accepts all six portal datasets. Only the transcript is required.
func BuildFull(carriera, prenotazioni, piano, tasse, anagrafica, isee M, oggi string) M {
	return buildInsights(insightsInput{carriera: carriera, prenotazioni: prenotazioni, piano: piano, tasse: tasse, anagrafica: anagrafica, isee: isee, oggi: oggi})
}

// Tentativi returns the attempt history for one exam code (the exam dossier's
// `tentativi` field), or nil when the code does not appear in the record or
// bookings.
func Tentativi(codice string, carriera, prenotazioni M, oggi string) any {
	storie := tentativi(insightsInput{
		carriera:     carriera,
		prenotazioni: prenotazioni,
		oggi:         oggi,
	})
	for _, s := range storie {
		if getStr(s, "codice") == codice {
			return s
		}
	}
	return nil
}
