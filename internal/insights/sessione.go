package insights

import (
	"math"
	"sort"
)

// Sessione ports the exam-session planner and the GET /carriera/sessione
// wiring: remaining plan exams (not superato), calendar sittings, active
// bookings, excluded codes, and today's ISO date. The TS optional
// orizzonteGiorni defaults to 150.
func Sessione(piano, prenotazioni M, appelli []M, escludi map[string]bool, oggi string) M {
	const orizzonteGiorni = 150
	a := addDays(oggi, orizzonteGiorni)

	mancanti := make([]M, 0)
	for _, e := range sliceField(piano, "esami") {
		if getStr(e, "stato") != "superato" {
			mancanti = append(mancanti, e)
		}
	}
	esami := make([]M, 0)
	for _, e := range mancanti {
		codice := getStr(e, "codice")
		if codice == "" || escludi[codice] {
			continue
		}
		esami = append(esami, e)
	}

	booked := make(map[string]string)
	for _, p := range sliceField(prenotazioni, "prenotazioni") {
		codice := getStr(p, "codice")
		data := getStr(p, "dataEsame")
		if codice != "" && data != "" && data >= oggi {
			booked[codice] = data
		}
	}

	candidati := make(map[string][]M)
	for _, e := range esami {
		codice := getStr(e, "codice")
		filtered := make([]M, 0)
		for _, x := range appelli {
			if getStr(x, "codice") != codice {
				continue
			}
			data := getStr(x, "dataEsame")
			if data == "" || !(data > oggi && data <= a) {
				continue
			}
			fine := getStr(x, "finePrenotazione")
			if fine != "" && !(fine >= oggi) && booked[codice] != data {
				continue
			}
			filtered = append(filtered, x)
		}
		sort.SliceStable(filtered, func(i, j int) bool {
			return cmpLocale(getStr(filtered[i], "dataEsame"), getStr(filtered[j], "dataEsame")) < 0
		})
		seen := make(map[string]bool)
		list := make([]M, 0, len(filtered))
		for _, x := range filtered {
			data := getStr(x, "dataEsame")
			if seen[data] {
				continue
			}
			seen[data] = true
			list = append(list, x)
		}
		candidati[codice] = list
	}

	order := append([]M(nil), esami...)
	sort.SliceStable(order, func(i, j int) bool {
		xi, xj := order[i], order[j]
		bi, bj := 1, 1
		if _, ok := booked[getStr(xi, "codice")]; ok {
			bi = 0
		}
		if _, ok := booked[getStr(xj, "codice")]; ok {
			bj = 0
		}
		if bi != bj {
			return bi < bj
		}
		li := len(candidati[getStr(xi, "codice")])
		lj := len(candidati[getStr(xj, "codice")])
		if li != lj {
			return li < lj
		}
		return getNumOr(xi, "cfu", 0) > getNumOr(xj, "cfu", 0)
	})

	type scelto struct {
		data string
		gap  float64
	}
	scelti := make([]scelto, 0)
	pianificati := make([]M, 0)
	senzaAppello := make([]M, 0)

	gapFor := func(cfu float64, hasCFU bool) float64 {
		if !hasCFU {
			cfu = 6
		}
		if cfu >= 12 {
			return 5
		}
		if cfu >= 9 {
			return 4
		}
		return 3
	}

	for _, e := range order {
		codice := getStr(e, "codice")
		list := candidati[codice]
		bookedDate, hasBooked := booked[codice]
		options := list
		if hasBooked {
			options = make([]M, 0)
			for _, x := range list {
				if getStr(x, "dataEsame") == bookedDate {
					options = append(options, x)
				}
			}
		}
		if len(options) == 0 {
			if !hasBooked {
				var cfu any
				if v, ok := getNum(e, "cfu"); ok {
					cfu = v
				}
				var nome any
				if v, ok := getOptStr(e, "nome"); ok {
					nome = v
				}
				senzaAppello = append(senzaAppello, M{
					"codice": codice,
					"nome":   nome,
					"cfu":    cfu,
				})
			}
			continue
		}
		eCFU, eHasCFU := getNum(e, "cfu")
		eGap := gapFor(eCFU, eHasCFU)
		fits := func(x M) bool {
			xData := getStr(x, "dataEsame")
			for _, s := range scelti {
				gap := math.Max(s.gap, eGap)
				if float64(daysBetween(s.data, xData)) < gap {
					return false
				}
			}
			return true
		}
		distance := func(x M) float64 {
			if len(scelti) == 0 {
				return math.Inf(1)
			}
			min := math.Inf(1)
			for _, s := range scelti {
				d := float64(daysBetween(s.data, getStr(x, "dataEsame")))
				if d < min {
					min = d
				}
			}
			return min
		}
		chosen := M(nil)
		chosenIdx := -1
		for i, x := range options {
			if fits(x) {
				chosenIdx = i
				break
			}
		}
		if chosenIdx >= 0 {
			chosen = options[chosenIdx]
		} else {
			sorted := append([]M(nil), options...)
			sort.SliceStable(sorted, func(i, j int) bool {
				return distance(sorted[i]) > distance(sorted[j])
			})
			chosen = sorted[0]
		}
		fitsChosen := fits(chosen)
		ravvicinato := !fitsChosen && !hasBooked

		chosenData := getStr(chosen, "dataEsame")
		scelti = append(scelti, scelto{data: chosenData, gap: eGap})

		alternative := make([]M, 0, len(list))
		for _, x := range list {
			if getStr(x, "dataEsame") != chosenData {
				alternative = append(alternative, x)
			}
		}

		statoPren := "sconosciuta"
		inizio := getStr(chosen, "inizioPrenotazione")
		fine := getStr(chosen, "finePrenotazione")
		if inizio != "" && fine != "" {
			if oggi < inizio {
				statoPren = "da_aprire"
			} else if oggi <= fine {
				statoPren = "aperta"
			} else {
				statoPren = "chiusa"
			}
		}

		var cfuVal any
		if eHasCFU {
			cfuVal = eCFU
		}
		var nomeVal any
		if v, ok := getOptStr(e, "nome"); ok {
			nomeVal = v
		}
		pianificati = append(pianificati, M{
			"codice":       codice,
			"nome":         nomeVal,
			"cfu":          cfuVal,
			"appello":      chosen,
			"alternative":  alternative,
			"prenotato":    hasBooked,
			"prenotazione": statoPren,
			"ravvicinato":  ravvicinato,
		})
	}
	sort.SliceStable(pianificati, func(i, j int) bool {
		ai := mapField(pianificati[i], "appello")
		aj := mapField(pianificati[j], "appello")
		return cmpLocale(getStr(ai, "dataEsame"), getStr(aj, "dataEsame")) < 0
	})
	return M{
		"da":           oggi,
		"a":            a,
		"pianificati":  pianificati,
		"senzaAppello": senzaAppello,
	}
}
