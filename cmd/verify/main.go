package main

import (
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/selfxplanatorium/delphee/internal/parse"
)

// Parser smoke-check against local captures. Reports counts only, never the
// parsed personal data.
const (
	captureDir = "captures"
	baseURL    = "https://delphi.uniroma2.it"
)

var accounts = []string{"graduated", "active"}

func latin1(b []byte) string {
	var sb strings.Builder
	sb.Grow(len(b))
	for _, c := range b {
		sb.WriteRune(rune(c))
	}
	return sb.String()
}

func readCapture(root *os.Root, acct, name string) (string, error) {
	b, err := root.ReadFile(path.Join(acct, name+".html"))
	if err != nil {
		return "", fmt.Errorf("read %s/%s/%s.html: %w", captureDir, acct, name, err)
	}
	return latin1(b), nil
}

func asMap(v any) parse.M {
	m, _ := v.(parse.M)
	return m
}

func asSlice(v any) []parse.M {
	s, _ := v.([]parse.M)
	return s
}

func populatedFields(m parse.M) int {
	n := 0
	for _, v := range m {
		switch x := v.(type) {
		case nil:
		case parse.M:
			n += populatedFields(x)
		default:
			n++
		}
	}
	return n
}

func countDettaglio(v any) int {
	switch d := v.(type) {
	case []string:
		return len(d)
	case []any:
		return len(d)
	default:
		return 0
	}
}

func verifyAccount(root *os.Root, acct string) error {
	fmt.Printf("\n========== %s ==========\n", acct)

	datiHTML, err := readCapture(root, acct, "datiStudente")
	if err != nil {
		return err
	}
	a := parse.Anagrafica(datiHTML, baseURL)
	dashHTML, err := readCapture(root, acct, "dashboard-laureati")
	if err != nil {
		return err
	}
	dash := parse.Dashboard(dashHTML)
	fmt.Printf("ANAGRAFICA: campi=%d statoCarriera=%t laurea=%t\n",
		populatedFields(a),
		dash["statoCarriera"] != nil,
		dash["laurea"] != nil,
	)

	carrieraHTML, err := readCapture(root, acct, "esamiVerbalizzati")
	if err != nil {
		return err
	}
	c := parse.Carriera(carrieraHTML)
	esami := asSlice(c["esami"])
	var superati, inCorso, nonSuperati, idonei, lode int
	var cfuTotali, cfuSuperati float64
	for _, e := range esami {
		stato, _ := e["stato"].(string)
		switch stato {
		case "superato":
			superati++
		case "in_corso":
			inCorso++
		case "non_superato":
			nonSuperati++
		case "idoneo":
			idonei++
		}
		cfu, _ := e["cfu"].(float64)
		cfuTotali += cfu
		if stato == "superato" || stato == "idoneo" {
			cfuSuperati += cfu
		}
		if voto := asMap(e["voto"]); voto != nil && voto["tipo"] == "trentesimi" && voto["lode"] == true {
			lode++
		}
	}
	fmt.Printf("CARRIERA: esami=%d superati=%d inCorso=%d nonSuperati=%d idonei=%d lode=%d cfuTotali=%g cfuSuperati=%g headerCampi=%d rendimentoCampi=%d\n",
		len(esami), superati, inCorso, nonSuperati, idonei, lode,
		cfuTotali, cfuSuperati,
		populatedFields(asMap(c["header"])),
		populatedFields(asMap(c["rendimento"])),
	)

	tasseHTML, err := readCapture(root, acct, "situazioneRateNew")
	if err != nil {
		return err
	}
	t := parse.Bollettini(tasseHTML)
	anni := asSlice(t["anni"])
	var rate, bollettini, dettaglio, convalidati, ricevute int
	for _, anno := range anni {
		for _, rata := range asSlice(anno["rate"]) {
			rate++
			for _, b := range asSlice(rata["bollettini"]) {
				bollettini++
				dettaglio += countDettaglio(b["dettaglio"])
				if convalidato, ok := b["convalidatoPagoPa"].(bool); ok && convalidato {
					convalidati++
				}
				if b["ricevuta"] != nil {
					ricevute++
				}
			}
		}
	}
	fmt.Printf("TASSE: anni=%d rate=%d bollettini=%d altri=%d dettaglio=%d convalidato=%d ricevute=%d studenteCampi=%d iscrizioneCampi=%d\n",
		len(anni), rate, bollettini, len(asSlice(t["altriBollettini"])), dettaglio, convalidati, ricevute,
		populatedFields(asMap(t["studente"])),
		populatedFields(asMap(t["iscrizione"])),
	)

	serviziHTML, err := readCapture(root, acct, "sStudentiAttivaServizi")
	if err != nil {
		return err
	}
	sv := parse.Servizi(serviziHTML, baseURL)
	servizi := asSlice(sv["servizi"])
	var codes, paths, infoLinks, descrizioni int
	for _, s := range servizi {
		codes += len(asSlice(s["codes"]))
		if s["path"] != nil {
			paths++
		}
		if s["infoLink"] != nil {
			infoLinks++
		}
		if s["descrizione"] != nil {
			descrizioni++
		}
	}
	fmt.Printf("SERVIZI: servizi=%d codes=%d path=%d infoLink=%d descrizione=%d\n",
		len(servizi), codes, paths, infoLinks, descrizioni,
	)

	certHTML, err := readCapture(root, acct, "preIndexCertificati")
	if err != nil {
		return err
	}
	ce := parse.Certificati(certHTML)
	certs := asSlice(ce["certificati"])
	parametri := 0
	for _, cert := range certs {
		if p, ok := cert["parametri"].(map[string]string); ok {
			parametri += len(p)
		}
	}
	fmt.Printf("CERTIFICATI: studenteCampi=%d certificati=%d parametri=%d limiteNote=%t\n",
		populatedFields(asMap(ce["studente"])),
		len(certs), parametri, ce["limiteNote"] != nil,
	)
	return nil
}

func run() error {
	root, err := os.OpenRoot(captureDir)
	if err != nil {
		return fmt.Errorf("open %s: %w", captureDir, err)
	}
	defer root.Close()
	for _, acct := range accounts {
		if err := verifyAccount(root, acct); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
