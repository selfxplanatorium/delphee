package parse

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func planFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func planTestFindExam(t *testing.T, esami []M, codice string) M {
	t.Helper()
	for _, e := range esami {
		if e["codice"] == codice {
			return e
		}
	}
	t.Fatalf("exam %s not found", codice)
	return nil
}

func TestPianoGOMPFixture(t *testing.T) {
	url := "https://uniroma2studenti.gomp.it/WorkFlow2011/Studenti/Composer/ElencoPiani.aspx"
	piani := Piani(string(planFixture(t, "elencoPiani.gomp.real.html")), url)
	if len(piani) != 1 {
		t.Fatalf("got %d piani, want 1", len(piani))
	}
	p := piani[0]
	want := M{
		"ps":             "11111111-1111-1111-1111-111111111111",
		"aa":             "2024/2025",
		"ultimaModifica": "04/10/2024 09:47:21",
		"denominazione":  "Curriculum unico",
		"status":         "Approvato",
		"composerUrl":    "https://uniroma2studenti.gomp.it/WorkFlow2011/Studenti/Composer/Composer.aspx?PS=11111111-1111-1111-1111-111111111111&CodiceAteneo=",
	}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("piano row:\n got %#v\nwant %#v", p, want)
	}

	empty := Piani("<html><body><form>UserName</form></body></html>", url)
	if empty == nil || len(empty) != 0 {
		t.Fatalf("login page should return empty non-nil slice, got %#v", empty)
	}
}

func TestPianoHTML(t *testing.T) {
	html := `<html><body>
		<span id="cdl">LINGUE NELLA SOCIETA DELL'INFORMAZIONE</span>
		<span class="anno">2</span>
		<table>
			<tr><th>Codice</th><th>Insegnamento</th><th>CFU</th><th>Anno</th><th>Stato</th></tr>
			<tr><td>8048033</td><td>LETTERATURA ITALIANA</td><td>12</td><td>1</td><td>Superato</td></tr>
			<tr><td></td><td>LINGUA INGLESE 1</td><td>6,5</td><td></td><td>In corso</td></tr>
			<tr><td>999</td><td>ALTRO</td><td>3</td><td>2</td><td></td></tr>
		</table>
	</body></html>`
	p := Piano(html, "https://example.test/Composer.aspx?PS=x")
	if p["cdl"] != "LINGUE NELLA SOCIETA DELL'INFORMAZIONE" || p["annoCorso"] != "2" {
		t.Fatalf("header fields wrong: %#v", p)
	}
	if p["composerUrl"] != "https://example.test/Composer.aspx?PS=x" {
		t.Fatalf("composerUrl = %#v", p["composerUrl"])
	}
	if p["esamiDa"] != nil {
		t.Fatalf("esamiDa = %#v, want nil", p["esamiDa"])
	}
	piani, ok := p["piani"].([]M)
	if !ok || len(piani) != 0 {
		t.Fatalf("piani = %#v, want empty []M", p["piani"])
	}
	esami, ok := p["esami"].([]M)
	if !ok || len(esami) != 3 {
		t.Fatalf("esami = %#v, want 3 rows", p["esami"])
	}
	wantFirst := M{
		"codice": "8048033", "nome": "LETTERATURA ITALIANA", "cfu": 12.0,
		"annoCorso": "1", "stato": "superato", "ssd": nil, "taf": nil, "gruppo": nil,
	}
	if !reflect.DeepEqual(esami[0], wantFirst) {
		t.Fatalf("first exam:\n got %#v\nwant %#v", esami[0], wantFirst)
	}
	if esami[1]["codice"] != nil || esami[1]["cfu"] != 6.5 || esami[1]["annoCorso"] != nil || esami[1]["stato"] != "in_corso" {
		t.Fatalf("second exam = %#v", esami[1])
	}
	if esami[2]["stato"] != "da_fare" {
		t.Fatalf("third exam stato = %#v", esami[2]["stato"])
	}

	empty := Piano("", nil)
	if empty["cdl"] != nil || empty["annoCorso"] != nil || empty["composerUrl"] != nil {
		t.Fatalf("empty page nullable fields: %#v", empty)
	}
	if list, ok := empty["esami"].([]M); !ok || list == nil || len(list) != 0 {
		t.Fatalf("empty page esami = %#v", empty["esami"])
	}
}

func TestPlanExamsPDFFixtureItems(t *testing.T) {
	var pages [][]planItem
	if err := json.Unmarshal(planFixture(t, "pianoPdf.items.json"), &pages); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	esami := planParseItems(pages)
	if len(esami) != 20 {
		t.Fatalf("got %d exams, want 20", len(esami))
	}
	total := 0.0
	for _, e := range esami {
		if cfu, ok := e["cfu"].(float64); ok {
			total += cfu
		}
	}
	if total != 180 {
		t.Fatalf("total CFU = %v, want 180", total)
	}
	wantFirst := M{
		"codice": "8048033", "nome": "LETTERATURA ITALIANA", "cfu": 12.0,
		"annoCorso": "1", "ssd": "L-FIL-LET/10", "taf": "A", "gruppo": "Insegnamenti obbligatori",
	}
	if !reflect.DeepEqual(esami[0], wantFirst) {
		t.Fatalf("first exam:\n got %#v\nwant %#v", esami[0], wantFirst)
	}
	if len(esami[0]) != 7 {
		t.Fatalf("first exam has %d keys, want 7", len(esami[0]))
	}
	foundThirdYear := false
	for _, e := range esami {
		if e["annoCorso"] == "3" && e["codice"] == "804001080" {
			foundThirdYear = true
		}
	}
	if !foundThirdYear {
		t.Fatal("804001080 not assigned to year 3")
	}
	wrapped := planTestFindExam(t, esami, "8047674")
	if wrapped["nome"] != "FONDAMENTI DI GLOTTOLOGIA E LINGUISTICA" {
		t.Fatalf("wrapped name = %#v", wrapped["nome"])
	}
	quadro7 := planTestFindExam(t, esami, "8047851")
	group, _ := quadro7["gruppo"].(string)
	if !strings.HasPrefix(group, "QUADRO 7") || quadro7["annoCorso"] != "1" || quadro7["cfu"] != 6.0 {
		t.Fatalf("quadro 7 exam = %#v", quadro7)
	}
	finale := planTestFindExam(t, esami, "804001080")
	if finale["taf"] != "E" || finale["ssd"] != nil || finale["cfu"] != 6.0 {
		t.Fatalf("final exam = %#v", finale)
	}
}

type planTestLine struct {
	x, top, size float64
	text         string
}

func planTestPDF(pages [][]planTestLine) []byte {
	var objs [][]byte
	// 1 catalog, 2 pages, then one page object per page, one font, then contents.
	pageIDs := make([]int, len(pages))
	contentIDs := make([]int, len(pages))
	nextID := 3
	for i := range pages {
		pageIDs[i] = nextID
		nextID++
	}
	fontID := nextID
	nextID++
	for i := range pages {
		contentIDs[i] = nextID
		nextID++
	}
	kids := make([]string, len(pages))
	for i, id := range pageIDs {
		kids[i] = fmt.Sprintf("%d 0 R", id)
	}
	objs = append(objs, []byte("<< /Type /Catalog /Pages 2 0 R >>"))
	objs = append(objs, []byte("<< /Type /Pages /Kids ["+strings.Join(kids, " ")+"] /Count "+fmt.Sprint(len(pages))+" >>"))
	for i := range pages {
		objs = append(objs, []byte(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 %d 0 R >> >> /Contents %d 0 R >>", fontID, contentIDs[i])))
	}
	objs = append(objs, []byte("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))
	escape := func(s string) string {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, "(", `\(`)
		s = strings.ReplaceAll(s, ")", `\)`)
		return s
	}
	for _, lines := range pages {
		var content bytes.Buffer
		for _, l := range lines {
			y := 842 - l.top
			fmt.Fprintf(&content, "BT /F1 %g Tf %g %g Td (%s) Tj ET\n", l.size, l.x, y, escape(l.text))
		}
		stream := content.Bytes()
		obj := append([]byte(fmt.Sprintf("<< /Length %d >>\nstream\n", len(stream))), stream...)
		obj = append(obj, []byte("endstream")...)
		objs = append(objs, obj)
	}
	var buf bytes.Buffer
	buf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs)+1)
	for i, obj := range objs {
		offsets[i+1] = buf.Len()
		fmt.Fprintf(&buf, "%d 0 obj\n", i+1)
		buf.Write(obj)
		buf.WriteString("\nendobj\n")
	}
	xref := buf.Len()
	fmt.Fprintf(&buf, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets[1:] {
		fmt.Fprintf(&buf, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&buf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return buf.Bytes()
}

func TestPlanExamsPDFCommand(t *testing.T) {
	if _, err := exec.LookPath("pdftohtml"); err != nil {
		t.Skipf("pdftohtml not available: %v", err)
	}
	pdf := planTestPDF([][]planTestLine{{
		{25, 30, 12, "HEADER"},
		{25, 72, 10, "Secondo anno"},
		{25, 100, 9, "Insegnamenti obbligatori"},
		{25, 125, 9, "Denominazione"},
		{250, 125, 9, "Att. Form."},
		{316, 125, 9, "SSD"},
		{358, 125, 9, "CFU"},
		{414, 125, 9, "Ore"},
		{25, 155, 9, "8048033 - LETTERATURA ITALIANA"},
		{267, 155, 9, "A"},
		{299, 155, 9, "L-FIL-LET/10"},
		{358, 155, 9, "12"},
		{414, 155, 9, "60"},
		{25, 185, 9, "8047674 - FONDAMENTI DI GLOTTOLOGIA E"},
		{25, 196, 9, "LINGUISTICA"},
		{267, 185, 9, "A"},
		{308, 185, 9, "L-LIN/01"},
		{358, 185, 9, "12"},
		{414, 185, 9, "60"},
		{358, 220, 9, "24"},
		{414, 220, 9, "120"},
		{25, 810, 8, "FOOTER"},
	}})
	esami, err := PlanExams(context.Background(), pdf)
	if err != nil {
		t.Fatalf("PlanExams: %v", err)
	}
	if len(esami) != 2 {
		t.Fatalf("got %d exams, want 2: %#v", len(esami), esami)
	}
	wantFirst := M{
		"codice": "8048033", "nome": "LETTERATURA ITALIANA", "cfu": 12.0,
		"annoCorso": "2", "ssd": "L-FIL-LET/10", "taf": "A", "gruppo": "Insegnamenti obbligatori",
	}
	if !reflect.DeepEqual(esami[0], wantFirst) {
		t.Fatalf("first PDF exam:\n got %#v\nwant %#v", esami[0], wantFirst)
	}
	if esami[1]["nome"] != "FONDAMENTI DI GLOTTOLOGIA E LINGUISTICA" ||
		esami[1]["ssd"] != "L-LIN/01" || esami[1]["cfu"] != 12.0 {
		t.Fatalf("second PDF exam = %#v", esami[1])
	}
}

func TestPlanExamsCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PlanExams(ctx, []byte("%PDF-1.4\n")); err == nil {
		t.Fatal("expected canceled context error")
	}
}

// Poppler declares a font only once, even when later pages reuse it.
func TestPlanExamsAcrossPages(t *testing.T) {
	if _, err := exec.LookPath("pdftohtml"); err != nil {
		t.Skip("pdftohtml unavailable")
	}
	var items [][]planItem
	if err := json.Unmarshal(planFixture(t, "pianoPdf.items.json"), &items); err != nil {
		t.Fatal(err)
	}
	pages := make([][]planTestLine, len(items))
	for i, page := range items {
		for _, item := range page {
			pages[i] = append(pages[i], planTestLine{item.X, 842 - item.Y, item.Size, item.Text})
		}
	}
	rows, err := PlanExams(t.Context(), planTestPDF(pages))
	if err != nil {
		t.Fatal(err)
	}
	var credits float64
	for _, row := range rows {
		cfu, _ := row["cfu"].(float64)
		credits += cfu
	}
	if len(rows) != 20 || credits != 180 {
		t.Fatalf("got %d exams, %.0f credits", len(rows), credits)
	}
}
