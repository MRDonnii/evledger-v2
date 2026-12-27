# EV Ledger – Smart Charge v2

Fremtidssikret v2-arkitektur til smart elbil-opladning, elprisoptimering, OCPP 1.6J/2.0.1 og laderegnskab — bygget som **én statisk Go-binærfil** med indlejret **TypeScript + React + Tailwind CSS v4** Web-UI og formel **OpenAPI 3.1**-kontrakt til Web, iOS-app og Home Assistant.

## Arkitektur
- **Backend (Go, nul CGO):** `modernc.org/sqlite` i WAL-mode med versionerede migrationer, isolerede goroutines pr. enhed, delt HTTP connection pool, `CommandGovernor` mod hurtig start/stop og Tesla-kabelfejl, sammenhængende 3-timers billigste vindue, indbygget OCPP 1.6J & 2.0.1-server og live SSE-strøm (`/api/v2/events`).
- **Frontend (TypeScript + React 19 + Tailwind CSS v4):** ~24 semantiske design-tokens (mørk + lys), interaktiv mobil touch-scrubbar SVG-elpris- & ladeplangraf, 2-trins sikkerhed på bilkommandoer, og kontekstuel ladestyring. Indlejret direkte i Go-binærfilen via `go:embed`.
- **Sikker side-om-side migrering:** Understøtter `--import-v1` (read-only import af v1-database inkl. scrypt-login, API-nøgler, sessioner og ture) med tvungen **Dry-Run (prøvekørsel)** som standard, så v2 kan testes parallelt uden at påvirke v1.

## Hurtig start
```bash
# Byg frontend + Go-binærfil lokalt
cd web && npm ci && npm run build && cd ..
go test ./...
go build -o evledger ./cmd/evledger
./evledger --addr :8782 --ocpp-port 8889 --data-dir ./data
```
