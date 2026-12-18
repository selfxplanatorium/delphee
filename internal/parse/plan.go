package parse

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// Study-plan parsers ported from the TypeScript client:
// - piano.ts: Delphi's static piano di studi wrapper page.
// - piano-gomp.ts: GOMP's ElencoPiani.aspx listing.
// - piano-pdf.ts: GOMP's study-plan PDF, converted to positioned text with
//   Poppler's pdftohtml and parsed by layout.

var (
	planExamCodeRe = regexp.MustCompile(`^(\d{6,9})\s*-\s*(.+)$`)
	planYearRe     = regexp.MustCompile(`(?i)^([a-z0-9_]+) anno$`)
	planPSRe       = regexp.MustCompile(`(?i)[?&]PS=([0-9a-f-]{36})`)
	planNumberRe   = regexp.MustCompile(`^[+-]?(?:\d+(?:\.\d*)?|\.\d+)`)
)

var planAnni = map[string]string{
	"primo":   "1",
	"secondo": "2",
	"terzo":   "3",
	"quarto":  "4",
	"quinto":  "5",
	"sesto":   "6",
}

func planFirstText(doc *goquery.Document, selectors []string) any {
	for _, sel := range selectors {
		t := Clean(doc.Find(sel).First().Text())
		if t != "" {
			return t
		}
	}
	return nil
}

func planStato(raw string) string {
	t := strings.ToLower(raw)
	if strings.Contains(t, "superat") {
		return "superato"
	}
	if strings.Contains(t, "corso") {
		return "in_corso"
	}
	return "da_fare"
}

func planFindTable(doc *goquery.Document) *goquery.Selection {
	var found *goquery.Selection
	doc.Find("table").Each(func(_ int, table *goquery.Selection) {
		if found != nil {
			return
		}
		var headers []string
		table.Find("tr").First().Find("td, th").Each(func(_ int, cell *goquery.Selection) {
			headers = append(headers, strings.ToLower(Clean(cell.Text())))
		})
		hasCodice, hasNome := false, false
		for _, h := range headers {
			if strings.Contains(h, "codice") {
				hasCodice = true
			}
			if strings.Contains(h, "insegnamento") || strings.Contains(h, "nome") || strings.Contains(h, "materia") {
				hasNome = true
			}
		}
		if hasCodice && hasNome {
			found = table
		}
	})
	return found
}

// Piano parses Delphi's studenti/pianoDiStudi/index.jsp page.
func Piano(html string, composerURL any) M {
	doc := Load(html)
	esami := make([]M, 0)
	if table := planFindTable(doc); table != nil {
		rows := table.Find("tr")
		rows.Slice(1, rows.Length()).Each(func(_ int, tr *goquery.Selection) {
			cells := tr.Find("td")
			if cells.Length() < 3 {
				return
			}
			codice := Null(Clean(cells.Eq(0).Text()))
			nome := Clean(cells.Eq(1).Text())
			if nome == "" {
				return
			}
			annoCorso := any(nil)
			if cells.Length() > 3 {
				annoCorso = Null(Clean(cells.Eq(3).Text()))
			}
			esami = append(esami, M{
				"codice":    codice,
				"nome":      nome,
				"cfu":       Float(Clean(cells.Eq(2).Text())),
				"annoCorso": annoCorso,
				"stato":     planStato(Clean(cells.Last().Text())),
				"ssd":       nil,
				"taf":       nil,
				"gruppo":    nil,
			})
		})
	}
	return M{
		"cdl":         planFirstText(doc, []string{"span#cdl", "span.cdl", "div.header-cdl", "td.cdl"}),
		"annoCorso":   planFirstText(doc, []string{"span#anno", "span.anno", "td.anno"}),
		"esami":       esami,
		"piani":       make([]M, 0),
		"composerUrl": composerURL,
		"esamiDa":     nil,
	}
}

func planResolveURL(pageURL, href string) any {
	href = strings.ReplaceAll(href, "&amp;", "&")
	base, err := url.Parse(pageURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil
	}
	ref, err := url.Parse(href)
	if err != nil {
		return nil
	}
	return base.ResolveReference(ref).String()
}

// Piani parses GOMP's ElencoPiani.aspx study-plan listing.
func Piani(html, pageURL string) []M {
	doc := Load(html)
	out := make([]M, 0)
	doc.Find("table tr").Each(func(_ int, tr *goquery.Selection) {
		cells := tr.Find("td")
		if cells.Length() < 4 {
			return
		}
		link := cells.Find("a[href*='Composer.aspx?PS=']").First()
		href, ok := link.Attr("href")
		if !ok || href == "" {
			return
		}
		var ps any
		if m := planPSRe.FindStringSubmatch(href); m != nil {
			ps = m[1]
		}
		out = append(out, M{
			"ps":             ps,
			"aa":             Null(Clean(cells.Eq(0).Text())),
			"ultimaModifica": Null(Clean(cells.Eq(1).Text())),
			"denominazione":  Null(Clean(cells.Eq(2).Text())),
			"status":         Null(Clean(cells.Eq(3).Text())),
			"composerUrl":    planResolveURL(pageURL, href),
		})
	})
	return out
}

const (
	planMaxPDFBytes = 64 << 20
	planMaxXMLBytes = 64 << 20
	planMaxErrBytes = 64 << 10
	planLeftMargin  = 40.0
	planRowBand     = 12.0
	planWrapGap     = 16.0
	planColumnEdge  = 240.0
)

type planLimitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	overflow bool
}

func (b *planLimitedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len() < b.limit {
		room := b.limit - b.buf.Len()
		if len(p) <= room {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:room])
			b.overflow = true
		}
	} else if len(p) > 0 {
		b.overflow = true
	}
	// Always report a full write so os/exec keeps draining the child's pipe
	// while memory remains bounded by limit.
	return len(p), nil
}

// planItem is one positioned text item, matching pdfjs's text-item geometry.
type planItem struct {
	X    float64 `json:"x"`
	Y    float64 `json:"y"`
	Text string  `json:"text"`
	Size float64 `json:"size"`
}

type planXMLPiece struct {
	x    float64
	text string
}

// Helvetica AFM advance widths (per 1000 em) for ASCII 32..126. pdftohtml only
// gives a merged line's left edge and total width; these approximate per-token
// offsets when a line contains several table columns.
var planCharWidths = [95]uint16{
	278, 278, 355, 556, 556, 889, 667, 191, 333, 333, 389, 584, 278, 333, 278, 278,
	556, 556, 556, 556, 556, 556, 556, 556, 556, 556, 278, 278, 584, 584, 584, 556,
	1015, 667, 667, 722, 722, 667, 611, 778, 722, 278, 500, 667, 556, 833, 722, 778,
	667, 778, 722, 667, 611, 722, 667, 944, 667, 667, 611, 278, 278, 278, 469, 556,
	333, 556, 556, 500, 556, 556, 278, 556, 556, 222, 222, 500, 222, 833, 556, 556,
	556, 556, 333, 500, 278, 556, 500, 722, 500, 500, 500, 334, 260, 334, 584,
}

func planCharWidth(r rune, size float64) float64 {
	w := uint16(556)
	if r >= 32 && r <= 126 {
		w = planCharWidths[r-32]
	}
	return float64(w) * size / 1000
}

func planTokenStarts(left, width, size float64, text string) ([]string, []float64) {
	tokens := strings.Fields(text)
	if len(tokens) == 0 {
		return nil, nil
	}
	space := planCharWidth(' ', size)
	widths := make([]float64, len(tokens))
	total := 0.0
	for i, tok := range tokens {
		w := 0.0
		for _, r := range tok {
			w += planCharWidth(r, size)
		}
		widths[i] = w
		total += w
		if i < len(tokens)-1 {
			total += space
		}
	}
	scale := 1.0
	if total > 0 && width > 0 {
		scale = width / total
	}
	xs := make([]float64, len(tokens))
	cursor := 0.0
	for i := range tokens {
		xs[i] = left + cursor*scale
		cursor += widths[i]
		if i < len(tokens)-1 {
			cursor += space
		}
	}
	return tokens, xs
}

func planSplitXMLText(left, width, size float64, text string) []planXMLPiece {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return nil
	}
	tokens, xs := planTokenStarts(left, width, size, text)
	if len(tokens) <= 1 {
		return []planXMLPiece{{x: left, text: text}}
	}
	if left >= planColumnEdge {
		pieces := make([]planXMLPiece, 0, len(tokens))
		for i, tok := range tokens {
			pieces = append(pieces, planXMLPiece{x: xs[i], text: tok})
		}
		return pieces
	}
	cut := len(tokens)
	for i, x := range xs {
		if x >= planColumnEdge {
			cut = i
			break
		}
	}
	if cut == len(tokens) {
		return []planXMLPiece{{x: left, text: text}}
	}
	pieces := make([]planXMLPiece, 0, len(tokens)-cut+1)
	if prefix := strings.Join(tokens[:cut], " "); prefix != "" {
		pieces = append(pieces, planXMLPiece{x: left, text: prefix})
	}
	for i := cut; i < len(tokens); i++ {
		pieces = append(pieces, planXMLPiece{x: xs[i], text: tokens[i]})
	}
	return pieces
}

func planExtractXML(data []byte) ([][]planItem, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = false
	var pages [][]planItem
	fonts := map[string]float64{}
	var page []planItem
	pageHeight := 0.0
	inText := false
	var textBuf strings.Builder
	var textTop, textLeft, textWidth float64
	textFont := ""

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse pdftohtml xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "page":
				pageHeight = 0
				page = nil
				for _, a := range t.Attr {
					if a.Name.Local == "height" {
						if v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64); err == nil {
							pageHeight = v
						}
					}
				}
			case "fontspec":
				id := ""
				size := 0.0
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "id":
						id = a.Value
					case "size":
						if v, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64); err == nil {
							size = v
						}
					}
				}
				if id != "" {
					fonts[id] = size
				}
			case "text":
				inText = true
				textBuf.Reset()
				textTop, textLeft, textWidth = 0, 0, 0
				textFont = ""
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "top":
						textTop, _ = strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
					case "left":
						textLeft, _ = strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
					case "width":
						textWidth, _ = strconv.ParseFloat(strings.TrimSpace(a.Value), 64)
					case "font":
						textFont = a.Value
					}
				}
			}
		case xml.CharData:
			if inText {
				textBuf.Write([]byte(t))
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "text":
				if !inText {
					continue
				}
				inText = false
				size := fonts[textFont]
				text := textBuf.String()
				if strings.TrimSpace(text) == "" || size <= 0 {
					continue
				}
				y := math.Round(pageHeight - textTop)
				rSize := math.Round(size)
				for _, piece := range planSplitXMLText(textLeft, textWidth, size, text) {
					page = append(page, planItem{
						X:    math.Round(piece.x),
						Y:    y,
						Text: piece.text,
						Size: rSize,
					})
				}
			case "page":
				pages = append(pages, page)
				page = nil
			}
		}
	}
	return pages, nil
}

// PlanExams converts a study-plan PDF to exams using Poppler's pdftohtml.
func PlanExams(ctx context.Context, pdf []byte) ([]M, error) {
	if len(pdf) == 0 {
		return nil, fmt.Errorf("pdftohtml: empty PDF")
	}
	if len(pdf) > planMaxPDFBytes {
		return nil, fmt.Errorf("pdftohtml: PDF exceeds %d bytes", planMaxPDFBytes)
	}
	// With stdin as the PDF ("-"), this pdftohtml version insists on an output
	// filename even with -stdout. A second "-" satisfies that check without
	// creating a file; XML still goes to stdout because -stdout is set.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "pdftohtml", "-xml", "-stdout", "-i", "-zoom", "1", "-", "-")
	cmd.Stdin = bytes.NewReader(pdf)
	stdout := &planLimitedBuffer{limit: planMaxXMLBytes}
	stderr := &planLimitedBuffer{limit: planMaxErrBytes}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.buf.String())
		if msg != "" {
			return nil, fmt.Errorf("pdftohtml: %w: %s", err, msg)
		}
		return nil, fmt.Errorf("pdftohtml: %w", err)
	}
	if stdout.overflow {
		return nil, fmt.Errorf("pdftohtml: XML output exceeds %d bytes", planMaxXMLBytes)
	}
	pages, err := planExtractXML(stdout.buf.Bytes())
	if err != nil {
		return nil, err
	}
	return planParseItems(pages), nil
}

func planColumn(x float64) string {
	if x < planColumnEdge {
		return ""
	}
	if x < 290 {
		return "taf"
	}
	if x < 350 {
		return "ssd"
	}
	if x < 400 {
		return "cfu"
	}
	return "other"
}

func planParseFloat(s string) any {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	m := planNumberRe.FindString(s)
	if m == "" {
		return nil
	}
	n, err := strconv.ParseFloat(m, 64)
	if err != nil || n == 0 {
		return nil
	}
	return n
}

type planRow struct {
	codice    any
	nome      string
	cfu       any
	annoCorso any
	ssd       any
	taf       any
	gruppo    any
	y         float64
	lastNameY float64
}

func planParseItems(pages [][]planItem) []M {
	rows := make([]*planRow, 0)
	var anno any
	var gruppo any

	for _, page := range pages {
		body := make([]planItem, 0, len(page))
		for _, item := range page {
			if item.Size >= 9 && item.Size <= 10 {
				body = append(body, item)
			}
		}
		lefts := make([]planItem, 0)
		for _, item := range body {
			if item.X < planLeftMargin {
				lefts = append(lefts, item)
			}
		}
		sort.SliceStable(lefts, func(i, j int) bool {
			return lefts[i].Y > lefts[j].Y
		})
		pageRows := make([]*planRow, 0)
		var last *planRow

		for _, item := range lefts {
			if m := planExamCodeRe.FindStringSubmatch(item.Text); m != nil {
				last = &planRow{
					codice:    m[1],
					nome:      strings.TrimSpace(m[2]),
					cfu:       nil,
					annoCorso: anno,
					ssd:       nil,
					taf:       nil,
					gruppo:    gruppo,
					y:         item.Y,
					lastNameY: item.Y,
				}
				pageRows = append(pageRows, last)
				continue
			}
			if last != nil && last.lastNameY-item.Y < planWrapGap && item.Text != "Denominazione" {
				last.nome = last.nome + " " + item.Text
				last.lastNameY = item.Y
				continue
			}
			last = nil
			if item.Text == "Denominazione" {
				continue
			}
			if m := planYearRe.FindStringSubmatch(item.Text); m != nil {
				if y, ok := planAnni[strings.ToLower(m[1])]; ok {
					anno = y
					gruppo = nil
					continue
				}
			}
			gruppo = item.Text
		}

		for _, item := range body {
			col := planColumn(item.X)
			if col == "" || col == "other" {
				continue
			}
			var row *planRow
			for _, candidate := range pageRows {
				if item.Y <= candidate.y && candidate.y-item.Y <= planRowBand {
					row = candidate
					break
				}
			}
			if row == nil {
				continue
			}
			switch col {
			case "taf":
				row.taf = item.Text
			case "ssd":
				row.ssd = item.Text
			case "cfu":
				row.cfu = planParseFloat(item.Text)
			}
		}
		rows = append(rows, pageRows...)
	}

	out := make([]M, 0, len(rows))
	for _, r := range rows {
		out = append(out, M{
			"codice":    r.codice,
			"nome":      r.nome,
			"cfu":       r.cfu,
			"annoCorso": r.annoCorso,
			"ssd":       r.ssd,
			"taf":       r.taf,
			"gruppo":    r.gruppo,
		})
	}
	return out
}
