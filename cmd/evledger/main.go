package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	evledgerv2 "github.com/MRDonnii/evledger-v2"
	"github.com/MRDonnii/evledger-v2/internal/api"
	"github.com/MRDonnii/evledger-v2/internal/auth"
	"github.com/MRDonnii/evledger-v2/internal/drivers"
	"github.com/MRDonnii/evledger-v2/internal/engine"
	"github.com/MRDonnii/evledger-v2/internal/store"
)

func main() {
	addr := flag.String("addr", envOr("EVLEDGER_ADDR", ":8782"), "HTTP listen-adresse")
	ocppPort := flag.Int("ocpp-port", envIntOr("EVLEDGER_OCPP_PORT", 8889), "OCPP 1.6J/2.0.1 WebSocket-port")
	dataDir := flag.String("data-dir", envOr("EVLEDGER_DATA_DIR", "/data"), "Datamappe til SQLite, backups og bilfotos")
	importV1 := flag.String("import-v1", envOr("EVLEDGER_IMPORT_V1", ""), "Valgfri sti til read-only v1 evledger.db der importeres ved tom v2-DB (tvinger Dry-Run)")
	mirrorURL := flag.String("mirror-url", envOr("EVLEDGER_V1_MIRROR_URL", ""), "Valgfri read-only v1-URL til live Shadow/Dry-Run spejling")
	mirrorKey := flag.String("mirror-key", envOr("EVLEDGER_V1_MIRROR_KEY", ""), "Bearer API-nøgle til read-only v1-mirror")
	flag.Parse()

	dbPath := filepath.Join(*dataDir, "evledger-v2.db")
	db, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("kunne ikke åbne database %s: %v", dbPath, err)
	}
	defer db.Close()

	// Idempotent førstegangs-import fra v1-backup/kopi hvis v2 endnu ikke har brugere eller biler
	if *importV1 != "" {
		hasUsers, _ := db.HasUsers()
		vehs, _ := db.ListVehicles()
		if !hasUsers && len(vehs) == 0 {
			if sum, err := db.ImportFromV1(*importV1); err != nil {
				log.Printf("ADVARSEL: v1-import fejlede (%s): %v", *importV1, err)
			} else {
				log.Printf("EV Ledger v2: importerede v1-data i Dry-Run: brugere=%d biler=%d ladere=%d sessioner=%d ture=%d telemetri=%d",
					sum.Users, sum.Vehicles, sum.Chargers, sum.Sessions, sum.Trips, sum.Telemetry)
			}
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	ocppAddr := ":" + strconv.Itoa(*ocppPort)
	ocppKnown := func(cpID string) bool {
		chargers, _ := db.ListChargers()
		for _, ch := range chargers {
			if ch.Driver == "ocpp" && ch.ID == cpID {
				return true
			}
		}
		return false
	}
	ocppSrv := drivers.NewOCPPServer(ocppAddr, ocppKnown, func(cat, sev, cpID, msg string) {
		db.AppendEvent(cat, sev, cpID, msg, "ocpp", "ok")
	})
	if err := ocppSrv.Start(ctx); err != nil {
		log.Printf("ADVARSEL: OCPP-server kunne ikke starte på %s: %v", ocppAddr, err)
	}

	secrets := drivers.LoadSecrets(*dataDir)
	mirror := drivers.NewV1MirrorClient(*mirrorURL, *mirrorKey)
	eng := engine.New(db, ocppSrv, *ocppPort, mirror, secrets)
	eng.Start(ctx)

	// Start valgfri Tailscale HTTPS-adgang, hvis /data/tailscale/tailscaled.state findes
	localPort := strings.TrimPrefix(*addr, ":")
	if idx := strings.LastIndex(localPort, ":"); idx >= 0 {
		localPort = localPort[idx+1:]
	}
	if localPort == "" {
		localPort = "8782"
	}
	drivers.StartTailscaleServe(ctx, *dataDir, "http://127.0.0.1:"+localPort)

	authMgr := auth.NewManager(db)
	apiSrv := api.New(db, authMgr, eng, *dataDir, evledgerv2.WebFS())

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	db.AppendEvent("system", "info", "", "EV Ledger – Smart Charge v2 startet", "startup", engine.AppVersion)
	log.Printf("EV Ledger v2 (%s) lytter på %s (OCPP %s, data %s)", engine.AppVersion, *addr, ocppAddr, *dataDir)

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
	}()

	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("HTTP-server fejl: %v", err)
	}
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

func envIntOr(key string, def int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
