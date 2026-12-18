package main

import (
	"bytes"
	"errors"
	"net/url"
)

func pdfBody(body []byte, contentType string) ([]byte, error) {
	if !planIsPDF(contentType) && !bytes.HasPrefix(body, []byte("%PDF-")) {
		return nil, errors.New("expected a PDF document")
	}
	return body, nil
}

func (a *api) liveDomandaIscrizione() ([]byte, error) {
	if _, err := a.liveGetText(livePathDomandaIscrizione); err != nil {
		return nil, err
	}
	res, err := a.liveFetch("/totem/jsp/stampa.pdf?tipoStampa=5", nil)
	if err != nil {
		return nil, err
	}
	return pdfBody(res.Body, res.ContentType)
}

func (a *api) livePrenotazioneRicevuta(ref liveRef) ([]byte, error) {
	if _, err := a.liveOpenPrenotazioni(); err != nil {
		return nil, err
	}
	if _, err := a.liveFetch(
		livePathPrenotazioniBase+"/visualizzaPrenotazioni.jsp",
		livePrenotazioneForm(ref, "Ristampa"),
	); err != nil {
		return nil, err
	}
	res, err := a.liveFetch("/totem/jsp/stampa.pdf?tipoStampa=16", nil)
	if err != nil {
		return nil, err
	}
	return pdfBody(res.Body, res.ContentType)
}

func (a *api) liveRicevuta(bollettinoID, rataID, aa string) ([]byte, error) {
	form := url.Values{}
	form.Set("ricevutaBollettino", "Ricevuta")
	form.Set("bollettinoId", bollettinoID)
	form.Set("rataId", rataID)
	form.Set("AA", aa)
	res, err := a.liveFetch(livePathTasse, form)
	if err != nil {
		return nil, err
	}
	return pdfBody(res.Body, res.ContentType)
}

func (a *api) liveCertificato(q url.Values) ([]byte, error) {
	params := url.Values{}
	for k, values := range q {
		if k == "path" {
			continue
		}
		for _, v := range values {
			params.Add(k, v)
		}
	}
	target := livePathCertificatiBase + "/" + q.Get("path")
	if qs := params.Encode(); qs != "" {
		target += "?" + qs
	}
	res, err := a.liveFetch(target, nil)
	if err != nil {
		return nil, err
	}
	return pdfBody(res.Body, res.ContentType)
}

func (a *api) document(path string, q url.Values) ([]byte, error) {
	switch path {
	case "/piano/pdf":
		return a.planPDF(q.Get("ps"))
	case "/iscrizione/domanda":
		return a.liveDomandaIscrizione()
	case "/prenotazioni/ricevuta":
		return a.livePrenotazioneRicevuta(liveRefFrom(q))
	case "/tasse/ricevuta":
		return a.liveRicevuta(q.Get("bollettinoId"), q.Get("rataId"), q.Get("aa"))
	case "/certificati/stampa":
		return a.liveCertificato(q)
	default:
		return nil, errors.New("unknown document route: " + path)
	}
}
