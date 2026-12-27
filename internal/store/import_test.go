package store_test

import (
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/MRDonnii/evledger-v2/internal/auth"
	"github.com/MRDonnii/evledger-v2/internal/store"
	_ "modernc.org/sqlite"
)

func TestImportFromV1PreservesAuthAndEnforcesDryRun(t *testing.T) {
	dir := t.TempDir()
	v1Path := filepath.Join(dir, "v1.db")
	v2Path := filepath.Join(dir, "v2.db")

	v1, err := sql.Open("sqlite", v1Path)
	if err != nil {
		t.Fatal(err)
	}
	defer v1.Close()

	pwHash, err := auth.HashPassword("TestKode123!")
	if err != nil {
		t.Fatal(err)
	}
	if !auth.VerifyPassword("TestKode123!", pwHash) {
		t.Fatal("scrypt password verification failed")
	}

	schema := `
	CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT, password_hash TEXT, role TEXT, display_name TEXT, rfid_tag TEXT, created_at TEXT, last_login TEXT);
	CREATE TABLE api_keys (id TEXT PRIMARY KEY, name TEXT, key_hash TEXT, prefix TEXT, role TEXT, created_at TEXT, last_used TEXT);
	CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT);
	CREATE TABLE vehicles (id TEXT PRIMARY KEY, name TEXT, model_key TEXT, body_style TEXT, capacity_kwh REAL, chemistry TEXT, charge_mode TEXT, target_soc REAL, min_soc REAL, session_target_soc REAL, ready_by TEXT, price_cap REAL, cheap_price_limit REAL, week_plan_enabled INTEGER, week_plan TEXT, one_time_deadline TEXT, one_time_target_soc REAL, soc REAL, range_km REAL, plugged INTEGER, charging INTEGER, image_url TEXT, api_driver TEXT, ha_config TEXT, commute_config TEXT, last_api_sync TEXT, color TEXT);
	CREATE TABLE chargers (id TEXT PRIMARY KEY, name TEXT, driver TEXT, config TEXT, max_current REAL, min_current REAL, phases INTEGER, supports_phase_switch INTEGER, main_fuse_a REAL, active_vehicle_id TEXT, circuit_id TEXT, enabled INTEGER);
	CREATE TABLE charge_sessions (id TEXT PRIMARY KEY, vehicle_id TEXT, vehicle_name TEXT, charger_id TEXT, charger_name TEXT, kind TEXT, started_at TEXT, ended_at TEXT, kwh REAL, cost REAL, currency TEXT, solar_share_pct REAL, start_soc REAL, end_soc REAL, location_name TEXT, note TEXT);
	CREATE TABLE trips (id TEXT PRIMARY KEY, vehicle_id TEXT, vehicle_name TEXT, started_at TEXT, ended_at TEXT, distance_km REAL, start_odometer_km REAL, end_odometer_km REAL, start_soc REAL, end_soc REAL, outside_temp_c REAL, is_business INTEGER, business_purpose TEXT, start_lat REAL, start_lon REAL, end_lat REAL, end_lon REAL);
	CREATE TABLE kv_archive (key TEXT PRIMARY KEY, value TEXT);
	`
	if _, err := v1.Exec(schema); err != nil {
		t.Fatal(err)
	}
	_, _ = v1.Exec(`INSERT INTO users VALUES ('u1','tester',?,'admin','Tester','','2026-12-01T00:00:00Z','')`, pwHash)
	_, _ = v1.Exec(`INSERT INTO settings VALUES ('dry_run','0'),('currency','DKK'),('secret_blob','enc:ignored')`)
	_, _ = v1.Exec(`INSERT INTO vehicles VALUES ('v1','TestEV','tesla_model_3_rwd','sedan',57.5,'lfp','smart',100,20,NULL,'06:15',2.0,NULL,0,'{}','',NULL,65,270,1,0,'','tesla','{}','{}','','')`)
	_, _ = v1.Exec(`INSERT INTO chargers VALUES ('c1','Wallbox','zaptec','{}',16,6,3,0,25,'v1','',1)`)
	_, _ = v1.Exec(`INSERT INTO charge_sessions VALUES ('s1','v1','TestEV','c1','Wallbox','home','2026-12-25T02:00:00Z','2026-12-25T04:00:00Z',22.5,27.0,'DKK',0,60,100,'Hjemme','')`)
	_, _ = v1.Exec(`INSERT INTO trips VALUES ('t1','v1','TestEV','2026-12-25T08:00:00Z','2026-12-25T08:30:00Z',32.5,10000,10032.5,95,85,4.0,1,'Kundebesøg',NULL,NULL,NULL,NULL)`)
	_, _ = v1.Exec(`INSERT INTO kv_archive VALUES ('veh_tel_v1','{"awake":true,"odometer_km":10032.5,"shift_state":"P"}'),('charge_rate:v1','{"1":{"kw":10.8,"n":50}}')`)

	db, err := store.Open(v2Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	sum, err := db.ImportFromV1(v1Path)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Users != 1 || sum.Vehicles != 1 || sum.Chargers != 1 || sum.Sessions != 1 || sum.Trips != 1 || sum.Telemetry != 1 || sum.LearnedBands != 1 {
		t.Fatalf("unexpected import summary: %+v", sum)
	}
	st, _ := db.GetSettings()
	if st["dry_run"] != "1" {
		t.Fatalf("expected dry_run=1 enforced on import, got %q", st["dry_run"])
	}
	if _, hasSecret := st["secret_blob"]; hasSecret {
		t.Fatalf("encrypted v1 blobs must not be copied verbatim")
	}
	// Login med importeret v1-adgangskode skal virke direkte
	mgr := auth.NewManager(db)
	u, _, err := mgr.Login("tester", "TestKode123!", "127.0.0.1")
	if err != nil || u == nil || u.Role != "admin" {
		t.Fatalf("expected v1 login to succeed in v2: user=%+v err=%v", u, err)
	}
}
