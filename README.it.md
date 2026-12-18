<p align="center">
  <img src="delphee-banner.svg" alt="Delphee" width="280">
</p>

# Delphee

[English](README.md)

Delphee è un servizio HTTP non ufficiale per il portale studenti Delphi dell'Università degli Studi di Roma Tor Vergata. Accede con le credenziali dello studente, legge le pagine del portale e restituisce in JSON i dati disponibili.

Il progetto include anche una piccola interfaccia web e un account demo offline. È un progetto personale e non è affiliato con l'università.

[![Go](https://img.shields.io/badge/Go-%E2%89%A51.26-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![Licenza](https://img.shields.io/badge/licenza-MIT-green)](LICENSE)

## Cosa offre

- Profilo dello studente e carriera universitaria
- Esami, esami pendenti, verbali aperti e appelli
- Prenotazioni d'esame con dettagli, ricevute, scheda per ogni esame ed esportazione nel calendario
- Programmi dei corsi e corsi aperti all'iscrizione
- Piano di studi, con gli esami del piano corrente letti dal PDF e il compositore GOMP nel browser
- Tasse, pagamenti, ricevute PDF e stato dell'autorizzazione ISEE-U
- Ristampa della domanda di iscrizione e certificati stampabili in PDF
- Statistiche: media ponderata, previsione di laurea, voto obiettivo, storico dei tentativi, percorso di carriera e lista per la laurea
- Pianificatore di sessione: un appello proposto per ogni esame mancante, con esportazione nel calendario
- Servizi per gli studenti e codici di attivazione
- Un'interfaccia web per consultare gli stessi dati
- Una demo offline che non contatta Delphi

L'API JSON legge soltanto da Delphi. Il mirror GOMP inoltra le richieste del browser a GOMP, quindi le modifiche fatte nel compositore dei piani sono reali.

Delphee dipende dalle pagine HTML di Delphi. Una modifica al portale può interrompere una o più funzioni.

## Requisiti

- Go 1.26 o successivo
- `pdftohtml` di poppler-utils per leggere i PDF dei piani di studi
- Credenziali studente di Tor Vergata per i dati reali

Le credenziali reali non servono per usare l'account demo.

## Avvio in locale

Clona il repository e avvia il server:

```sh
git clone https://github.com/selfxplanatorium/delphee.git
cd delphee
go run .
```

Go scarica le dipendenze del modulo al primo avvio. L'interfaccia web e gli asset statici sono incorporati nel binario da `web/*.html` e `src/server/static`, quindi non serve una build separata del frontend.

Apri `http://localhost:7822` e accedi con l'account demo:

| Campo | Valore |
| --- | --- |
| Matricola | `0000000` |
| Password | `demo` |

La demo usa dati di esempio e blocca le richieste verso l'esterno. È utile per lavorare sull'interfaccia e per i test manuali, ma non riproduce ogni risposta di un account Delphi reale.

## Richiesta API

Accedi per ottenere un bearer token:

```sh
curl -s -X POST http://localhost:7822/session/login \
  -H 'content-type: application/json' \
  -d '{"matricola":"0000000","password":"demo"}'
```

La risposta ha questa forma:

```json
{
  "token": "TOKEN",
  "state": "logged_in",
  "matricola": "0000000",
  "since": 0,
  "lastError": null
}
```

Usa il token restituito per una rotta dati:

```sh
curl -s http://localhost:7822/anagrafica \
  -H 'Authorization: Bearer TOKEN'
```

Consulta il [riferimento API](docs/api.md) per tutte le rotte, i parametri e gli errori comuni.

## Configurazione

Delphee legge queste variabili d'ambiente opzionali all'avvio:

| Variabile | Valore predefinito | Scopo |
| --- | --- | --- |
| `DELPHI_BASE_URL` | `https://delphi.uniroma2.it` | URL base di Delphi |
| `PORT` | `7822` | Porta del server HTTP |
| `LOG_LEVEL` | `info` | Livello dei log |
| `NODE_ENV` | `development` | Modalità di esecuzione e formato dei log; mantenuta per compatibilità con il precedente runtime Node |

Il server carica anche un file `.env` locale, se presente. Le credenziali degli studenti non sono valori di configurazione. I client le inviano a `POST /session/login`.

## Sviluppo e test

Usa il toolchain Go per il normale sviluppo:

```sh
go run .
go vet ./...
go test -race ./...
go build -o delphee .
./delphee
```

I test usano fixture HTML di Delphi anonimizzate in `tests/fixtures`. Non richiedono un account studente reale.

Node.js non serve per eseguire, compilare o testare il servizio. Gli script Playwright facoltativi per gli screenshot in `scripts/*.mjs` usano Node.js e la dipendenza di sviluppo facoltativa `playwright-core`.

## Stato di Docker

Il repository contiene un `Dockerfile` multi-stage e una configurazione Compose per un servizio collegato a `127.0.0.1:7821`. Lo stage di build usa Go 1.26 e compila un binario statico con gli asset web incorporati. Lo stage di runtime gira come utente non privilegiato su Alpine, include i certificati CA e poppler-utils (`pdftohtml`), definisce un healthcheck e non contiene il runtime Node.js.

Leggi [operazioni e deployment](docs/operations.md) prima di usare il servizio fuori dallo sviluppo locale.

## Documentazione

- [Riferimento API](docs/api.md)
- [Architettura](docs/architecture.md)
- [Operazioni e deployment](docs/operations.md)
- [Note sul design dell'interfaccia](DESIGN.md)
- [Indice della documentazione](DOCS.md)

## Sicurezza e privacy

Le sessioni, le credenziali e i dati in cache restano nella memoria del processo. La cache è associata a ogni sessione. Una sessione inattiva può essere rimossa dopo 30 minuti e il controllo viene eseguito ogni 5 minuti. Anche il logout e l'arresto del processo eliminano lo stato della sessione.

Un bearer token permette di accedere alla sessione Delphee dello studente. Non salvarlo nei log e non inviarlo su una connessione non cifrata. Il server non offre TLS, storage condiviso o una protezione completa per l'esposizione pubblica.

L'applicazione evita di registrare credenziali, cookie, token e header di autorizzazione. I messaggi di errore del sistema esterno possono comunque contenere dati imprevisti. Considera quindi i log potenzialmente sensibili e configura con attenzione conservazione e accesso.

Leggi [architettura](docs/architecture.md) e [operazioni e deployment](docs/operations.md) per il comportamento completo e i limiti del servizio.

## Stato del progetto

Delphee è un progetto personale e non ufficiale. Dipende da un sistema universitario che il maintainer non controlla. Usalo a tuo rischio, controlla il codice prima di fornire le credenziali e considera necessaria manutenzione quando Delphi cambia.

## Licenza

Delphee è distribuito con [licenza MIT](LICENSE).
