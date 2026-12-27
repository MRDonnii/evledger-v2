package api

import (
	"net/http"

	"github.com/MRDonnii/evledger-v2/internal/engine"
)

// handleOpenAPI eksponerer EV Ledger v2's formelle OpenAPI 3.1-kontrakt til TypeScript, Swift og Home Assistant.
func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	spec := map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":       "EV Ledger – Smart Charge v2 API",
			"version":     engine.AppVersion,
			"description": "Typet REST + SSE kontrakt til Web-UI, native iOS-app, Home Assistant og AI-agenter.",
		},
		"paths": map[string]any{
			"/api/v2/health":              map[string]any{"get": map[string]any{"summary": "Server-helbred og version"}},
			"/api/v2/auth/me":             map[string]any{"get": map[string]any{"summary": "Aktuel bruger og setup-status"}},
			"/api/v2/auth/login":          map[string]any{"post": map[string]any{"summary": "Log ind med brugernavn og adgangskode"}},
			"/api/v2/auth/logout":         map[string]any{"post": map[string]any{"summary": "Log ud og ryd session"}},
			"/api/v2/state":               map[string]any{"get": map[string]any{"summary": "Komplet server-beregnet DashboardState (biler, ladere, planer, grafer, checks)"}},
			"/api/v2/events":              map[string]any{"get": map[string]any{"summary": "Server-Sent Events live-strøm af DashboardState"}},
			"/api/v2/prices":              map[string]any{"get": map[string]any{"summary": "15-minutters elpriser og prognose"}},
			"/api/v2/vehicles/{id}":       map[string]any{"patch": map[string]any{"summary": "Opdatér lademodus, mål-SoC, klar-tid eller engangstur"}},
			"/api/v2/vehicles/{id}/command": map[string]any{"post": map[string]any{"summary": "Send bilkommando (respekterer Dry-Run)"}},
			"/api/v2/sessions":            map[string]any{"get": map[string]any{"summary": "Ladesessioner med batteriprocent, energi og pris"}},
			"/api/v2/trips":               map[string]any{"get": map[string]any{"summary": "Registrerede køreture i kørebogen"}},
			"/api/v2/trips/{id}":          map[string]any{"patch": map[string]any{"summary": "Skift privat/erhverv og formål på en køretur"}},
			"/api/v2/history":             map[string]any{"get": map[string]any{"summary": "Månedsoversigt og samlet regnskab"}},
			"/api/v2/logs":                map[string]any{"get": map[string]any{"summary": "Hændelses- og kommandolog inkl. Dry-Run-beslutninger"}},
			"/api/v2/settings":            map[string]any{"get": map[string]any{"summary": "Læs indstillinger"}, "patch": map[string]any{"summary": "Opdatér indstillinger inkl. dry_run"}},
			"/api/v2/api-keys":            map[string]any{"get": map[string]any{"summary": "List API-nøgler"}, "post": map[string]any{"summary": "Opret ny Bearer API-nøgle"}},
			"/api/v2/backup/now":          map[string]any{"post": map[string]any{"summary": "Tag WAL-sikker SQLite-backup nu"}},
			"/api/v2/export/sessions.csv": map[string]any{"get": map[string]any{"summary": "Download regnskab som CSV"}},
		},
	}
	writeJSON(w, http.StatusOK, spec)
}
