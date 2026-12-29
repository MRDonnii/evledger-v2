package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	_ "modernc.org/sqlite"
)

// DB indkapsler en WAL-baseret SQLite-database med versionerede migrationer og serialiserede skrivninger.
type DB struct {
	path string
	sql  *sql.DB
	mu   sync.RWMutex
}

// Open åbner SQLite-databasen i WAL-mode og kører alle afventende migrationer.
func Open(path string) (*DB, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("opret db-mappe: %w", err)
		}
	}
	dsn := path
	if path != ":memory:" {
		dsn = fmt.Sprintf("file:%s?_pragma=busy_timeout(15000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", path)
	}
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("åbn sqlite: %w", err)
	}
	// SQLite trives bedst med 1 fast skrive-forbindelse i WAL-mode; ingen lock-storms.
	sqlDB.SetMaxOpenConns(1)
	sqlDB.SetMaxIdleConns(1)

	if err := sqlDB.Ping(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	d := &DB{path: path, sql: sqlDB}
	if err := d.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	return d, nil
}

func (d *DB) Close() error {
	return d.sql.Close()
}

func (d *DB) Path() string {
	return d.path
}

// Backup skriver en 100 % konsistent WAL-sikker kopi til destinationen via SQLite VACUUM INTO.
func (d *DB) Backup(ctx context.Context, dstPath string) error {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dstPath)
	_, err := d.sql.ExecContext(ctx, "VACUUM INTO ?", dstPath)
	return err
}

type migration struct {
	version int
	name    string
	sql     string
}

var migrations = []migration{
	{
		version: 1,
		name:    "initial_v2_schema",
		sql: `
CREATE TABLE IF NOT EXISTS users (
	id            TEXT PRIMARY KEY,
	username      TEXT NOT NULL UNIQUE,
	password_hash TEXT NOT NULL,
	role          TEXT NOT NULL DEFAULT 'family',
	display_name  TEXT NOT NULL DEFAULT '',
	rfid_tag      TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL,
	last_login    TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS auth_sessions (
	token_hash TEXT PRIMARY KEY,
	user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL,
	mfa        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_auth_sessions_expires ON auth_sessions(expires_at);

CREATE TABLE IF NOT EXISTS api_keys (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	key_hash   TEXT NOT NULL UNIQUE,
	prefix     TEXT NOT NULL,
	role       TEXT NOT NULL DEFAULT 'admin',
	created_at TEXT NOT NULL,
	last_used  TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS vehicles (
	id                  TEXT PRIMARY KEY,
	name                TEXT NOT NULL,
	model_key           TEXT NOT NULL DEFAULT 'custom',
	model_name          TEXT NOT NULL DEFAULT '',
	body_style          TEXT NOT NULL DEFAULT 'sedan',
	capacity_kwh        REAL NOT NULL DEFAULT 60.0,
	chemistry           TEXT NOT NULL DEFAULT 'nmc',
	charge_mode         TEXT NOT NULL DEFAULT 'smart',
	target_soc          REAL NOT NULL DEFAULT 80.0,
	min_soc             REAL NOT NULL DEFAULT 20.0,
	session_target_soc  REAL,
	ready_by            TEXT NOT NULL DEFAULT '07:00',
	price_cap           REAL NOT NULL DEFAULT 2.0,
	cheap_price_limit   REAL,
	week_plan_enabled   INTEGER NOT NULL DEFAULT 0,
	week_plan_json      TEXT NOT NULL DEFAULT '{}',
	one_time_deadline   TEXT NOT NULL DEFAULT '',
	one_time_target_soc REAL,
	soc                 REAL,
	range_km            REAL,
	plugged             INTEGER NOT NULL DEFAULT 0,
	charging            INTEGER NOT NULL DEFAULT 0,
	image_url           TEXT NOT NULL DEFAULT '',
	api_driver          TEXT NOT NULL DEFAULT 'manual',
	ha_config_json      TEXT NOT NULL DEFAULT '{}',
	commute_config_json TEXT NOT NULL DEFAULT '{}',
	last_api_sync       TEXT NOT NULL DEFAULT '',
	supports_commands   INTEGER NOT NULL DEFAULT 0,
	color               TEXT NOT NULL DEFAULT '#38bdf8'
);

CREATE TABLE IF NOT EXISTS vehicle_telemetry (
	vehicle_id       TEXT PRIMARY KEY REFERENCES vehicles(id) ON DELETE CASCADE,
	awake            INTEGER NOT NULL DEFAULT 0,
	locked           INTEGER,
	climate_on       INTEGER,
	sentry_mode      INTEGER,
	defrost_on       INTEGER,
	inside_temp_c    REAL,
	outside_temp_c   REAL,
	driver_temp_c    REAL,
	odometer_km      REAL,
	shift_state      TEXT NOT NULL DEFAULT '',
	speed_kmh        REAL,
	latitude         REAL,
	longitude        REAL,
	charge_limit_soc REAL,
	charger_power_kw REAL,
	is_home          INTEGER,
	location_name    TEXT NOT NULL DEFAULT '',
	updated_at       TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS learned_charge_rates (
	vehicle_id TEXT NOT NULL REFERENCES vehicles(id) ON DELETE CASCADE,
	band       INTEGER NOT NULL,
	kw         REAL NOT NULL,
	samples    INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (vehicle_id, band)
);

CREATE TABLE IF NOT EXISTS active_plans (
	vehicle_id  TEXT PRIMARY KEY REFERENCES vehicles(id) ON DELETE CASCADE,
	mode        TEXT NOT NULL,
	target_soc  REAL NOT NULL,
	deadline    TEXT NOT NULL,
	blocks_json TEXT NOT NULL DEFAULT '[]',
	updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS chargers (
	id                    TEXT PRIMARY KEY,
	name                  TEXT NOT NULL,
	driver                TEXT NOT NULL DEFAULT 'simulator',
	config_json           TEXT NOT NULL DEFAULT '{}',
	max_current_a         REAL NOT NULL DEFAULT 16.0,
	min_current_a         REAL NOT NULL DEFAULT 6.0,
	phases                INTEGER NOT NULL DEFAULT 3,
	supports_phase_switch INTEGER NOT NULL DEFAULT 0,
	main_fuse_a           REAL NOT NULL DEFAULT 25.0,
	active_vehicle_id     TEXT NOT NULL DEFAULT '',
	circuit_id            TEXT NOT NULL DEFAULT '',
	enabled               INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE IF NOT EXISTS charge_sessions (
	id              TEXT PRIMARY KEY,
	vehicle_id      TEXT NOT NULL DEFAULT '',
	vehicle_name    TEXT NOT NULL DEFAULT '',
	charger_id      TEXT NOT NULL DEFAULT '',
	charger_name    TEXT NOT NULL DEFAULT '',
	kind            TEXT NOT NULL DEFAULT 'home',
	started_at      TEXT NOT NULL,
	ended_at        TEXT NOT NULL DEFAULT '',
	kwh             REAL NOT NULL DEFAULT 0.0,
	cost            REAL NOT NULL DEFAULT 0.0,
	currency        TEXT NOT NULL DEFAULT 'DKK',
	solar_share_pct REAL NOT NULL DEFAULT 0.0,
	start_soc       REAL,
	end_soc         REAL,
	location_name   TEXT NOT NULL DEFAULT '',
	note            TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_charge_sessions_started ON charge_sessions(started_at DESC);
CREATE INDEX IF NOT EXISTS idx_charge_sessions_vehicle ON charge_sessions(vehicle_id, started_at DESC);

CREATE TABLE IF NOT EXISTS trips (
	id                TEXT PRIMARY KEY,
	vehicle_id        TEXT NOT NULL DEFAULT '',
	vehicle_name      TEXT NOT NULL DEFAULT '',
	started_at        TEXT NOT NULL,
	ended_at          TEXT NOT NULL DEFAULT '',
	distance_km       REAL NOT NULL DEFAULT 0.0,
	start_odometer_km REAL,
	end_odometer_km   REAL,
	start_soc         REAL,
	end_soc           REAL,
	outside_temp_c    REAL,
	business          INTEGER NOT NULL DEFAULT 0,
	purpose           TEXT NOT NULL DEFAULT '',
	start_lat         REAL,
	start_lon         REAL,
	end_lat           REAL,
	end_lon           REAL
);
CREATE INDEX IF NOT EXISTS idx_trips_started ON trips(started_at DESC);

CREATE TABLE IF NOT EXISTS event_log (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	timestamp TEXT NOT NULL,
	category  TEXT NOT NULL,
	severity  TEXT NOT NULL DEFAULT 'info',
	entity_id TEXT NOT NULL DEFAULT '',
	message   TEXT NOT NULL,
	reason    TEXT NOT NULL DEFAULT '',
	result    TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_event_log_ts ON event_log(id DESC);

CREATE TABLE IF NOT EXISTS price_cache (
	start_utc TEXT PRIMARY KEY,
	end_utc   TEXT NOT NULL,
	price     REAL NOT NULL,
	estimated INTEGER NOT NULL DEFAULT 0,
	co2       REAL
);
`,
	},
	{
		version: 2,
		name:    "full_v1_settings_parity",
		sql: `
CREATE TABLE IF NOT EXISTS circuits (
	id            TEXT PRIMARY KEY,
	name          TEXT NOT NULL,
	max_current_a REAL NOT NULL DEFAULT 25.0,
	max_power_w   REAL NOT NULL DEFAULT 0.0,
	parent_id     TEXT NOT NULL DEFAULT '',
	created_at    TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS solar_sites (
	id                TEXT PRIMARY KEY,
	name              TEXT NOT NULL,
	driver            TEXT NOT NULL DEFAULT 'ha_bridge',
	template_id       TEXT NOT NULL DEFAULT '',
	config_json       TEXT NOT NULL DEFAULT '{}',
	battery_priority  TEXT NOT NULL DEFAULT 'car_first',
	battery_grid_lock INTEGER NOT NULL DEFAULT 1,
	cloud_buffer_s    INTEGER NOT NULL DEFAULT 180,
	export_price      REAL NOT NULL DEFAULT 0.0,
	enabled           INTEGER NOT NULL DEFAULT 1,
	created_at        TEXT NOT NULL DEFAULT ''
);

ALTER TABLE vehicles ADD COLUMN vin TEXT NOT NULL DEFAULT '';
ALTER TABLE vehicles ADD COLUMN rfid_tag TEXT NOT NULL DEFAULT '';
ALTER TABLE vehicles ADD COLUMN priority INTEGER NOT NULL DEFAULT 1;
ALTER TABLE vehicles ADD COLUMN default_charge_mode TEXT NOT NULL DEFAULT '';
ALTER TABLE vehicles ADD COLUMN plan_strategy TEXT NOT NULL DEFAULT 'daily';
ALTER TABLE vehicles ADD COLUMN bonus_soc REAL NOT NULL DEFAULT 90.0;
ALTER TABLE vehicles ADD COLUMN lfp_calibration_days INTEGER NOT NULL DEFAULT 14;
ALTER TABLE vehicles ADD COLUMN smart_days_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE vehicles ADD COLUMN notify_morning_receipt INTEGER NOT NULL DEFAULT 1;
ALTER TABLE vehicles ADD COLUMN notify_evening_warning INTEGER NOT NULL DEFAULT 1;
ALTER TABLE vehicles ADD COLUMN notify_cheap_fill INTEGER NOT NULL DEFAULT 1;
`,
	},
	{
		version: 3,
		name:    "rich_vehicle_telemetry",
		sql: `
ALTER TABLE vehicle_telemetry ADD COLUMN details_json TEXT NOT NULL DEFAULT '{}';
`,
	},
	{
		version: 4,
		name:    "vehicle_telemetry_heading",
		sql: `
ALTER TABLE vehicle_telemetry ADD COLUMN heading REAL;
`,
	},
	{
		version: 5,
		name:    "runtime_state",
		sql: `
CREATE TABLE IF NOT EXISTS runtime_state (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
`,
	},
	{
		// Solladning og ukendte valg findes ikke i styringen. En gemt 'off' i charge_mode får lov at stå (den betyder Stop),
		// men som normal tilstand ville den gøre knappen Smart til et stop.
		version: 6,
		name:    "clean_charge_modes",
		sql: `
UPDATE vehicles SET charge_mode='smart' WHERE charge_mode NOT IN ('smart','price_cap','now','pause','off','manual');
UPDATE vehicles SET default_charge_mode='price_cap' WHERE charge_mode='price_cap' AND default_charge_mode='';
UPDATE vehicles SET default_charge_mode='smart' WHERE default_charge_mode NOT IN ('smart','price_cap','manual');
UPDATE runtime_state SET value=json_set(value,'$.mode','smart') WHERE (key LIKE 'control:%' OR key LIKE 'plan:%') AND json_valid(value)
	AND json_extract(value,'$.mode') NOT IN ('smart','price_cap','now','pause','off','manual','');
`,
	},
	{
		version: 7,
		name:    "trip_routes",
		sql: `
CREATE TABLE IF NOT EXISTS trip_routes (
	trip_id     TEXT PRIMARY KEY,
	points_json TEXT NOT NULL
);
`,
	},
}

func (d *DB) migrate() error {
	d.mu.Lock()
	defer d.mu.Unlock()

	if _, err := d.sql.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		return fmt.Errorf("opret schema_migrations: %w", err)
	}
	for _, m := range migrations {
		var exists int
		err := d.sql.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, m.version).Scan(&exists)
		if err != nil {
			return err
		}
		if exists > 0 {
			continue
		}
		tx, err := d.sql.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(m.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("migration %d (%s): %w", m.version, m.name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, datetime('now'))`, m.version, m.name); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
