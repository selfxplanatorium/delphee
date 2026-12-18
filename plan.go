package main

import (
	"errors"

	"net/url"
	"regexp"
	"strings"

	"github.com/selfxplanatorium/delphee/internal/parse"
	"github.com/selfxplanatorium/delphee/internal/portal"
)

const (
	planPathIndex        = "/totem/jsp/studenti/pianoDiStudi/index.jsp"
	planPathGOMPElenco   = "/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx"
	planPathGOMPComposer = "/WorkFlow2011/Studenti/Composer/Composer.aspx"
)

var (
	planPSRe    = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	planDraftRe = regexp.MustCompile(`(?i)bozza|respint|annullat`)
)

func planComposerURL(base string) string {
	u, err := url.Parse(base)
	if err != nil {
		return strings.TrimRight(base, "/") + planPathIndex
	}
	ref, err := url.Parse(planPathIndex)
	if err != nil {
		return strings.TrimRight(base, "/") + planPathIndex
	}
	return u.ResolveReference(ref).String()
}

func planEmpty(composerURL string) M {
	return M{
		"cdl":         nil,
		"annoCorso":   nil,
		"esami":       []M{},
		"piani":       []M{},
		"composerUrl": composerURL,
		"esamiDa":     nil,
	}
}

// planIsGOMPURL validates the absolute SSO destination before handing it to
// the GOMP client. Only GOMP hosts are acceptable.
func planIsGOMPURL(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "\r\n\x00") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || !u.IsAbs() || u.User != nil || u.Opaque != "" || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "gomp.it" || strings.HasSuffix(host, ".gomp.it")
}

func planHTML(res portal.Response) string {
	if res.Text != "" {
		return res.Text
	}
	return string(res.Body)
}

func planIsPDF(contentType string) bool {
	return strings.Contains(strings.ToLower(contentType), "pdf")
}

func planResolveElenco(ssoURL string) string {
	base, err := url.Parse(ssoURL)
	if err != nil {
		return "https://uniroma2studenti.gomp.it" + planPathGOMPElenco
	}
	ref, err := url.Parse(planPathGOMPElenco)
	if err != nil {
		return "https://uniroma2studenti.gomp.it" + planPathGOMPElenco
	}
	return base.ResolveReference(ref).String()
}

func planComposerPath(ps string) string {
	return planPathGOMPComposer + "?PS=" + url.QueryEscape(ps) + "&CodiceAteneo="
}

func planCurrentPiano(piani []M) M {
	for _, p := range piani {
		ps := str(p["ps"])
		if ps == "" {
			continue
		}
		if planDraftRe.MatchString(str(p["status"])) {
			continue
		}
		return p
	}
	return nil
}

func (a *api) planSSOHop() (portal.Response, error) {
	return a.s.client.Inspect(a.ctx, planPathIndex)
}

func (a *api) planStatuses() (map[string]string, error) {
	states := make(map[string]string)
	v, err := a.get("/carriera", nil)
	if err != nil {
		return nil, err
	}
	carriera, ok := v.(M)
	if !ok {
		return states, nil
	}
	for _, e := range derivedMaps(carriera["esami"]) {
		code := str(e["codice"])
		if code == "" {
			continue
		}
		switch str(e["stato"]) {
		case "superato", "idoneo":
			states[code] = "superato"
		case "in_corso":
			if states[code] != "superato" {
				states[code] = "in_corso"
			}
		}
	}
	return states, nil
}

// planFromGOMP reads the plan listing and the current plan's exams through one
// SSO session. Non-credential failures are returned as an error for plan() to
// turn into the empty response.
func (a *api) planFromGOMP(ssoURL string) (M, error) {
	out := planEmpty(planComposerURL(a.s.base))
	g := portal.NewGomp()
	if err := g.Open(a.ctx, ssoURL); err != nil {
		return out, err
	}
	defer g.Close()

	res, err := g.Get(a.ctx, planPathGOMPElenco)
	if err != nil {
		return out, err
	}
	piani := parse.Piani(planHTML(res), planResolveElenco(ssoURL))
	if piani == nil {
		piani = []M{}
	}
	out["piani"] = piani

	// The plan list remains useful when the PDF is unavailable.
	piano := planCurrentPiano(piani)
	if piano == nil {
		return out, nil
	}
	pdf, err := g.Get(a.ctx, planComposerPath(str(piano["ps"])))
	if err != nil || !planIsPDF(pdf.ContentType) {
		return out, nil
	}
	rows, err := parse.PlanExams(a.ctx, pdf.Body)
	if err != nil {
		return out, nil
	}
	states, err := a.planStatuses()
	if errors.Is(err, portal.ErrCredentials) {
		return nil, err
	}
	if err != nil {
		return out, nil
	}
	for _, row := range rows {
		state := states[str(row["codice"])]
		if state == "" {
			state = "da_fare"
		}
		row["stato"] = state
	}
	out["esami"] = rows
	out["esamiDa"] = M{"aa": piano["aa"], "status": piano["status"]}
	return out, nil
}

// plan ports Api.getPiano: parse Delphi's own listing, or follow the GOMP SSO
// redirect, read the plan list, and attach the current plan's exams. Any
// failure other than invalid credentials degrades to the empty plan.
func (a *api) plan() (M, error) {
	composerURL := planComposerURL(a.s.base)
	out := planEmpty(composerURL)
	if a.s.client == nil {
		return out, nil
	}
	hop, err := a.planSSOHop()
	if err != nil {
		if errors.Is(err, portal.ErrCredentials) {
			return nil, err
		}
		return out, nil
	}
	if !planIsGOMPURL(hop.Location) {
		parsed := parse.Piano(planHTML(hop), composerURL)
		if parsed == nil {
			return out, nil
		}
		return parsed, nil
	}
	got, err := a.planFromGOMP(hop.Location)
	if err != nil {
		if errors.Is(err, portal.ErrCredentials) {
			return nil, err
		}
		return out, nil
	}
	return got, nil
}

// planPDF downloads one plan from GOMP using a fresh SSO session, matching
// Api.getPianoPdf.
func (a *api) planPDF(ps string) ([]byte, error) {
	if !planPSRe.MatchString(ps) {
		return nil, errors.New("invalid_piano")
	}
	if a.s.client == nil {
		return nil, errors.New("piano is not on gomp")
	}
	hop, err := a.planSSOHop()
	if err != nil {
		return nil, err
	}
	if !planIsGOMPURL(hop.Location) {
		return nil, errors.New("piano is not on gomp")
	}
	g := portal.NewGomp()
	if err := g.Open(a.ctx, hop.Location); err != nil {
		return nil, err
	}
	defer g.Close()
	res, err := g.Get(a.ctx, planComposerPath(ps))
	if err != nil {
		return nil, err
	}
	if !planIsPDF(res.ContentType) {
		return nil, errors.New("gomp piano is not a pdf")
	}
	return res.Body, nil
}
