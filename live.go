package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/selfxplanatorium/delphee/internal/parse"
	"github.com/selfxplanatorium/delphee/internal/portal"
)

const (
	livePathDashboard         = "/totem/jsp/Iscrizioni/sStudentiLaureatiLogin.jsp?language=IT"
	livePathAnagrafica        = "/totem/jsp/Iscrizioni/datiStudente.jsp"
	livePathCarriera          = "/totem/jsp/Iscrizioni/esamiVerbalizzati.jsp"
	livePathTasse             = "/totem/jsp/Iscrizioni/situazioneRateNew.jsp"
	livePathServizi           = "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp"
	livePathCertificati       = "/totem/jsp/studenti/stampaCertificati/preIndexCertificati.jsp"
	livePathCertificatiBase   = "/totem/jsp/studenti/stampaCertificati"
	livePathVerbali           = "/totem/jsp/studenti/esami/verbaliNonChiusi.jsp"
	livePathEsamiPendenti     = "/totem/jsp/studenti/esami/esamiPendenti.jsp"
	livePathPrenotazioniMenu  = "/totem/jsp/prenotazioni/menuPrenotazioni.jsp"
	livePathPrenotazioniBase  = "/totem/jsp/prenotazioni"
	livePathIsee              = "/totem/jsp/studenti/autorizzaAccessoInps/autorizzazione.jsp"
	livePathCorsiBase         = "/totem/jsp/IscCorsiStudente"
	livePathDomandaIscrizione = "/totem/jsp/Iscrizioni/StampaDomandaEngine.jsp"
)

func currentAA(now time.Time) string {
	y := now.Year()
	if now.Month() >= time.September {
		return fmt.Sprintf("%d/%d", y, y+1)
	}
	return fmt.Sprintf("%d/%d", y-1, y)
}

type liveRef struct {
	id, index, ordine string
}

func liveRefFrom(q url.Values) liveRef {
	return liveRef{
		id:     q.Get("id"),
		index:  q.Get("index"),
		ordine: q.Get("ordine"),
	}
}

func (a *api) liveFetch(path string, form url.Values) (portal.Response, error) {
	return a.s.client.Fetch(a.ctx, path, form)
}

func liveEncodeComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func (a *api) liveGetText(path string) (string, error) {
	res, err := a.liveFetch(path, nil)
	if err != nil {
		return "", err
	}
	return res.Text, nil
}

func (a *api) liveCarriera() (any, error) {
	html, err := a.liveGetText(livePathCarriera)
	if err != nil {
		return nil, err
	}
	parsed := parse.Carriera(html)
	header := derivedMap(parsed["header"])
	if len(derivedMaps(parsed["esami"])) == 0 && str(header["matricola"]) == "" {
		return nil, errors.New("empty carriera")
	}
	return parsed, nil
}

func (a *api) liveAnagrafica() (any, error) {
	res, err := a.liveFetch(livePathAnagrafica, nil)
	if err != nil {
		return nil, err
	}
	// Following the dashboard redirect breaks subsequent requests in this session.
	dashRes, err := a.s.client.Inspect(a.ctx, livePathDashboard)
	if err != nil {
		return nil, err
	}
	base := parse.Anagrafica(res.Text, a.s.base)
	if str(base["cognome"]) == "" && str(base["matricola"]) == "" {
		return nil, errors.New("empty anagrafica")
	}
	if dashRes.Status == 200 {
		for k, v := range parse.Dashboard(dashRes.Text) {
			base[k] = v
		}
	} else {
		base["statoCarriera"] = nil
		base["laurea"] = nil
	}
	if fotoURL := str(base["fotoUrl"]); fotoURL != "" {
		base["fotoUrl"] = a.liveEmbedFoto(fotoURL)
	} else {
		base["fotoUrl"] = nil
	}
	return base, nil
}

func (a *api) liveEmbedFoto(url string) any {
	res, err := a.liveFetch(url, nil)
	if err != nil {
		return nil
	}
	body := res.Body
	if len(body) == 0 {
		return nil
	}
	ct := res.ContentType
	if ct == "" {
		ct = "image/jpeg"
	}
	return "data:" + ct + ";base64," + base64.StdEncoding.EncodeToString(body)
}

func (a *api) liveBollettini() (any, error) {
	html, err := a.liveGetText(livePathTasse)
	if err != nil {
		return nil, err
	}
	parsed := parse.Bollettini(html)
	studente := derivedMap(parsed["studente"])
	if str(studente["matricola"]) == "" && len(derivedMaps(parsed["anni"])) == 0 {
		return nil, errors.New("empty bollettini")
	}
	return parsed, nil
}

func (a *api) liveServizi() (any, error) {
	html, err := a.liveGetText(livePathServizi)
	if err != nil {
		return nil, err
	}
	parsed := parse.Servizi(html, a.s.base)
	if len(derivedMaps(parsed["servizi"])) == 0 {
		return nil, errors.New("empty servizi")
	}
	return parsed, nil
}

func (a *api) liveServizioDettaglio(path string) (any, error) {
	if _, err := a.liveGetText(livePathServizi); err != nil {
		return nil, err
	}
	res, err := a.liveFetch(path, nil)
	if err != nil {
		return nil, err
	}
	html := res.Text
	codes := parse.Codes(html)
	if codes == nil {
		codes = []M{}
	}
	var azione any
	if len(codes) == 0 {
		azione = parse.Azione(html, a.s.base)
	}
	return M{"codes": codes, "azione": azione}, nil
}

func (a *api) liveCertificati() (any, error) {
	html, err := a.liveGetText(livePathCertificati)
	if err != nil {
		return nil, err
	}
	parsed := parse.Certificati(html)
	studente := derivedMap(parsed["studente"])
	if len(derivedMaps(parsed["certificati"])) == 0 && str(studente["matricola"]) == "" {
		return nil, errors.New("empty certificati")
	}
	return parsed, nil
}

func (a *api) liveVerbali() (any, error) {
	html, err := a.liveGetText(livePathVerbali)
	if err != nil {
		return nil, err
	}
	parsed := parse.Verbali(html)
	header := derivedMap(parsed["header"])
	if str(header["matricola"]) == "" {
		return nil, errors.New("empty verbali")
	}
	return parsed, nil
}

func (a *api) liveEsamiPendenti() (any, error) {
	html, err := a.liveGetText(livePathEsamiPendenti)
	if err != nil {
		return nil, err
	}
	parsed := parse.Pendenti(html)
	header := derivedMap(parsed["header"])
	if str(header["matricola"]) == "" {
		return nil, errors.New("empty esami pendenti")
	}
	return parsed, nil
}

func (a *api) liveCalendarioEsami(q url.Values) (any, error) {
	anno := strings.TrimSpace(q.Get("anno"))
	if anno == "" {
		anno = currentAA(a.now)
	}
	sessione := strings.TrimSpace(q.Get("sessione"))
	if sessione == "" {
		sessione = "TUTTE"
	}
	iniziale := strings.TrimSpace(q.Get("iniziale"))
	if iniziale == "" {
		iniziale = "-1"
	}
	datainizio := strings.TrimSpace(q.Get("datainizio"))
	datafine := strings.TrimSpace(q.Get("datafine"))

	load := func() ([]M, error) {
		if _, err := a.liveFetch(livePathPrenotazioniMenu, nil); err != nil {
			return nil, err
		}
		if _, err := a.liveFetch(livePathPrenotazioniMenu+"?Entra=calendarioEsami.jsp", nil); err != nil {
			return nil, err
		}
		form := url.Values{}
		form.Set("iniziale", iniziale)
		form.Set("anno", anno)
		form.Set("sessione", sessione)
		form.Set("datainizio", datainizio)
		form.Set("datafine", datafine)
		form.Set("Avanti", "Avanti")
		res, err := a.liveFetch(livePathPrenotazioniBase+"/calendarioEsami.jsp", form)
		if err != nil {
			return nil, err
		}
		return parse.Calendario(res.Text), nil
	}
	rows, err := load()
	if err != nil {
		if errors.Is(err, portal.ErrCredentials) {
			return nil, err
		}
		return []M{}, nil
	}
	if rows == nil {
		rows = []M{}
	}
	return rows, nil
}

func (a *api) liveInfoInsegnamento(idCorIns string) (any, error) {
	if _, err := a.liveGetText(livePathPrenotazioniMenu); err != nil {
		return nil, err
	}
	if _, err := a.liveGetText(livePathPrenotazioniMenu + "?Entra=calendarioEsami.jsp"); err != nil {
		return nil, err
	}
	html, err := a.liveGetText(
		livePathPrenotazioniBase + "/calendarioEsami.jsp?info=si&pagina=1&idCorIns=" + liveEncodeComponent(idCorIns),
	)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(strings.ToLower(html), "informazioni didattiche") {
		return nil, errors.New("info insegnamento page not found")
	}
	return parse.Info(html), nil
}

func (a *api) liveAppelli(insegnamento string) (any, error) {
	path := "/totem/jsp/prenotazioni/preVisualizzaPrenotabili.jsp?insegnamento=" + liveEncodeComponent(insegnamento)
	res, err := a.liveFetch(path, nil)
	if err != nil {
		return []M{}, nil
	}
	rows := parse.Appelli(res.Text)
	if rows == nil {
		rows = []M{}
	}
	return rows, nil
}

func (a *api) liveOpenPrenotazioni() (string, error) {
	if _, err := a.liveGetText(livePathPrenotazioniMenu); err != nil {
		return "", err
	}
	if _, err := a.liveGetText(livePathPrenotazioniMenu + "?Entra=submenuPrenotazioni.jsp"); err != nil {
		return "", err
	}
	return a.liveGetText(
		livePathPrenotazioniBase + "/submenuPrenotazioni.jsp?Entra=visualizzaPrenotazioni.jsp&attiva=no",
	)
}

func livePrenotazioneForm(ref liveRef, azione string) url.Values {
	form := url.Values{}
	form.Set("azione", azione)
	form.Set("com_doc", "")
	form.Set("attiva", "no")
	form.Set("ordine", ref.ordine)
	form.Set("indexPrenotazione", ref.index)
	form.Set("idPrenotazioneSeguita", ref.id)
	return form
}

func (a *api) livePrenotazioni() (any, error) {
	html, err := a.liveOpenPrenotazioni()
	if err != nil {
		return nil, err
	}
	return parse.Prenotazioni(html), nil
}

func (a *api) livePrenotazioneDettaglio(ref liveRef) (any, error) {
	if _, err := a.liveOpenPrenotazioni(); err != nil {
		return nil, err
	}
	res, err := a.liveFetch(
		livePathPrenotazioniBase+"/visualizzaPrenotazioni.jsp",
		livePrenotazioneForm(ref, "Dettagli"),
	)
	if err != nil {
		return nil, err
	}
	parsed := parse.Dettaglio(res.Text)
	if str(parsed["insegnamento"]) == "" {
		return nil, errors.New("empty prenotazione dettaglio")
	}
	return parsed, nil
}

func (a *api) liveCorsi() (any, error) {
	if _, err := a.liveGetText(livePathCorsiBase + "/menuIscrizioni.jsp"); err != nil {
		return nil, err
	}
	emailPage, err := a.liveGetText(
		livePathCorsiBase + "/menuIscrizioni.jsp?Entra=preVisualizzaIscrivibiliEmail.jsp",
	)
	if err != nil {
		return nil, err
	}
	email := ""
	if v, ok := parse.Load(emailPage).Find(`input[name="email"]`).Attr("value"); ok {
		email = strings.TrimSpace(v)
	}
	form := url.Values{}
	form.Set("email", email)
	form.Set("avanti", "Avanti")
	if _, err := a.liveFetch(livePathCorsiBase+"/preVisualizzaIscrivibiliEmail.jsp", form); err != nil {
		return nil, err
	}
	search := url.Values{}
	search.Set("tipo", "1")
	search.Set("esame", "")
	search.Set("docente", "")
	search.Set("mostra", "Avanti")
	search.Set("clic", "1")
	res, err := a.liveFetch(livePathCorsiBase+"/preVisualizzaIscrivibili.jsp", search)
	if err != nil {
		return nil, err
	}
	return parse.Corsi(res.Text), nil
}

func (a *api) liveIsee() (any, error) {
	html, err := a.liveGetText(livePathIsee)
	if err != nil {
		if errors.Is(err, portal.ErrCredentials) {
			return nil, err
		}
		return M{"autorizzazioni": []M{}}, nil
	}
	return parse.Isee(html), nil
}

func (a *api) liveGeneraCodice(ctxPath, azionePath string) (any, error) {
	if _, err := a.liveGetText(livePathServizi); err != nil {
		return nil, err
	}
	if _, err := a.liveFetch(ctxPath, nil); err != nil {
		return nil, err
	}
	res, err := a.liveFetch(azionePath, nil)
	if err != nil {
		return nil, err
	}
	return M{"code": parse.GeneratedCode(res.Text)}, nil
}

func (a *api) live(path string, q url.Values) (any, error) {
	switch path {
	case "/carriera":
		return a.liveCarriera()
	case "/appelli":
		if insegnamento := strings.TrimSpace(q.Get("insegnamento")); insegnamento != "" {
			return a.liveAppelli(insegnamento)
		}
		return a.liveCalendarioEsami(q)
	case "/appelli/info":
		return a.liveInfoInsegnamento(q.Get("idCorIns"))
	case "/piano":
		return a.plan()
	case "/anagrafica":
		return a.liveAnagrafica()
	case "/tasse":
		return a.liveBollettini()
	case "/servizi":
		return a.liveServizi()
	case "/servizi/dettaglio":
		return a.liveServizioDettaglio(strings.TrimSpace(q.Get("path")))
	case "/servizi/genera":
		return a.liveGeneraCodice(strings.TrimSpace(q.Get("ctx")), strings.TrimSpace(q.Get("path")))
	case "/certificati":
		return a.liveCertificati()
	case "/verbali":
		return a.liveVerbali()
	case "/esami-pendenti":
		return a.liveEsamiPendenti()
	case "/tasse/isee":
		return a.liveIsee()
	case "/corsi":
		return a.liveCorsi()
	case "/prenotazioni":
		return a.livePrenotazioni()
	case "/prenotazioni/dettaglio":
		return a.livePrenotazioneDettaglio(liveRefFrom(q))
	default:
		return nil, fmt.Errorf("unknown live route: %s", path)
	}
}
