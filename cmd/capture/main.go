package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"

	"github.com/joho/godotenv"
	"github.com/selfxplanatorium/delphee/internal/portal"
)

const (
	captureDir  = "captures"
	defaultBase = "https://delphi.uniroma2.it"
)

type account struct {
	Tag       string `json:"tag"`
	Matricola string `json:"matricola"`
	Password  string `json:"password"`
}

type route struct {
	Name string
	Path string
}

type row struct {
	Account     string `json:"account"`
	Name        string `json:"name"`
	Status      int    `json:"status"`
	Bytes       int    `json:"bytes"`
	ContentType string `json:"contentType"`
	FinalPath   string `json:"finalPath"`
}

var routes = []route{
	{Name: "dashboard-laureati", Path: "/totem/jsp/Iscrizioni/sStudentiLaureatiLogin.jsp?language=IT"},
	{Name: "dashboard-regolari", Path: "/totem/jsp/Iscrizioni/sStudentiRegolariLogin.jsp?language=IT"},
	{Name: "datiStudente", Path: "/totem/jsp/Iscrizioni/datiStudente.jsp"},
	{Name: "esamiVerbalizzati", Path: "/totem/jsp/Iscrizioni/esamiVerbalizzati.jsp"},
	{Name: "situazioneRateNew", Path: "/totem/jsp/Iscrizioni/situazioneRateNew.jsp"},
	{Name: "sStudentiAttivaServizi", Path: "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp"},
	{Name: "preIndexCertificati", Path: "/totem/jsp/studenti/stampaCertificati/preIndexCertificati.jsp"},
	{Name: "pianoDiStudi", Path: "/totem/jsp/studenti/pianoDiStudi/index.jsp"},
	{Name: "esamiPendenti", Path: "/totem/jsp/studenti/esami/esamiPendenti.jsp"},
	{Name: "verbaliNonChiusi", Path: "/totem/jsp/studenti/esami/verbaliNonChiusi.jsp"},
	{Name: "menuPrenotazioni", Path: "/totem/jsp/prenotazioni/menuPrenotazioni.jsp"},
	{Name: "calendarioEsami", Path: "/totem/jsp/prenotazioni/calendarioEsami.jsp"},

	// Servizi activation sub-pages — the `?Entra=` flows behind each service link,
	// so we can integrate them natively in the wrapper instead of only proxying.
	// (An account that lacks a given service redirects back to the list; the
	// captured status/finalPath shows which ones actually resolved.)
	{Name: "serv-office365-menu", Path: "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp?Entra=../emailMicrosoft/menuEmail.jsp"},
	{Name: "serv-office365-resetpw", Path: "/totem/jsp/emailMicrosoft/menuEmail.jsp?Entra=resetPassword.jsp"},
	{Name: "serv-office365-stato", Path: "/totem/jsp/emailMicrosoft/menuEmail.jsp?Entra=attivaAccount.jsp&Lista=yes"},
	{Name: "serv-nationalinstruments", Path: "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp?Entra=../Iscrizioni/sStudentiAttivaNationalInstruments.jsp"},
	{Name: "serv-mycampus", Path: "/totem/jsp/Iscrizioni/sStudentiAttivaServizi.jsp?Entra=../myCampus/richiestaAttivazione.jsp"},
}

var tagRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Accounts come from CAPTURE_ACCOUNTS (JSON array of {tag,matricola,password}).
// The wrapper no longer keeps any account in config, so this is required.
func loadAccounts() ([]account, error) {
	raw := os.Getenv("CAPTURE_ACCOUNTS")
	if raw == "" {
		return nil, errors.New(`CAPTURE_ACCOUNTS is required, e.g. CAPTURE_ACCOUNTS='[{"tag":"me","matricola":"...","password":"..."}]'`)
	}
	var accounts []account
	if err := json.Unmarshal([]byte(raw), &accounts); err != nil {
		return nil, fmt.Errorf("invalid CAPTURE_ACCOUNTS: %w", err)
	}
	if len(accounts) == 0 {
		return nil, errors.New("CAPTURE_ACCOUNTS is empty")
	}
	for i, acct := range accounts {
		if !tagRe.MatchString(acct.Tag) {
			return nil, fmt.Errorf("account %d: invalid tag", i)
		}
		if acct.Matricola == "" || acct.Password == "" {
			return nil, fmt.Errorf("account %q: missing credentials", acct.Tag)
		}
	}
	return accounts, nil
}

func loadBase() (string, error) {
	_ = godotenv.Load()
	base := os.Getenv("DELPHI_BASE_URL")
	if base == "" {
		base = defaultBase
	}
	base = strings.TrimRight(base, "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("invalid DELPHI_BASE_URL")
	}
	return base, nil
}

func writePrivateFile(root *os.Root, name string, data []byte) error {
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func captureAccount(ctx context.Context, base string, acct account, out *os.Root) []row {
	fmt.Printf("\n=== %s ===\n", acct.Tag)

	client := portal.New(base)
	defer client.Close()

	if err := client.Login(ctx, acct.Matricola, acct.Password); err != nil {
		fmt.Printf("login FAILED: %v\n", err)
		return nil
	}
	fmt.Println("login: OK")

	rows := make([]row, 0, len(routes))
	for _, route := range routes {
		res, err := client.Fetch(ctx, route.Path, nil)
		if err != nil {
			rows = append(rows, row{
				Account:   acct.Tag,
				Name:      route.Name,
				Status:    -1,
				FinalPath: err.Error(),
			})
			fmt.Printf("  %-24s ERR  %v\n", route.Name, err)
			continue
		}
		if err := writePrivateFile(out, route.Name+".html", res.Body); err != nil {
			rows = append(rows, row{
				Account:   acct.Tag,
				Name:      route.Name,
				Status:    -1,
				FinalPath: err.Error(),
			})
			fmt.Printf("  %-24s ERR  %v\n", route.Name, err)
			continue
		}
		r := row{
			Account:     acct.Tag,
			Name:        route.Name,
			Status:      res.Status,
			Bytes:       len(res.Body),
			ContentType: res.ContentType,
			FinalPath:   res.Location,
		}
		rows = append(rows, r)
		fmt.Printf("  %-24s %d  %7db  %s\n", route.Name, r.Status, r.Bytes, r.FinalPath)
	}
	return rows
}

func run() error {
	accounts, err := loadAccounts()
	if err != nil {
		return err
	}
	base, err := loadBase()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(captureDir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(captureDir, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(captureDir)
	if err != nil {
		return err
	}
	defer root.Close()

	summary := make([]row, 0)
	ctx := context.Background()

	for _, acct := range accounts {
		if err := root.MkdirAll(acct.Tag, 0o700); err != nil {
			return fmt.Errorf("account %q: %w", acct.Tag, err)
		}
		if err := root.Chmod(acct.Tag, 0o700); err != nil {
			return fmt.Errorf("account %q: %w", acct.Tag, err)
		}
		acctRoot, err := root.OpenRoot(acct.Tag)
		if err != nil {
			return fmt.Errorf("account %q: %w", acct.Tag, err)
		}
		rows := captureAccount(ctx, base, acct, acctRoot)
		if err := acctRoot.Close(); err != nil {
			return fmt.Errorf("account %q: %w", acct.Tag, err)
		}
		summary = append(summary, rows...)
	}

	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	if err := writePrivateFile(root, "summary.json", data); err != nil {
		return err
	}
	fmt.Println("\ncaptures/summary.json written")
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
