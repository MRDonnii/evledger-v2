package store

import (
	"path/filepath"
	"testing"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func TestOldChargeModesAreCleanedAtStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for id, m := range map[string][2]string{"a": {"solar", ""}, "b": {"solar_cheapest", "solar"}, "c": {"off", "price_cap"}, "d": {"now", "off"}, "e": {"fixed", "manual"}, "f": {"price_cap", ""}} {
		if err := db.SaveVehicle(domain.Vehicle{ID: id, Name: id, ChargeMode: domain.ChargeMode(m[0]), DefaultChargeMode: m[1]}); err != nil {
			t.Fatal(err)
		}
	}
	memory := map[string][2]string{
		"control:x": {`{"mode":"solar_cheapest","user_stopped":true}`, `{"mode":"smart","user_stopped":true}`},
		"plan:x":    {`{"mode":"solar"}`, `{"mode":"smart"}`},
		"control:y": {`{"mode":"now"}`, `{"mode":"now"}`},
		"control:z": {`{"user_stopped":true}`, `{"user_stopped":true}`},
		"limit:x":   {`16`, `16`},
		"plan:q":    {`ikke json`, `ikke json`},
	}
	for k, v := range memory {
		if _, err := db.sql.Exec(`INSERT INTO runtime_state(key,value,updated_at) VALUES(?,?,'')`, k, v[0]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.sql.Exec(`DELETE FROM schema_migrations WHERE version = 6`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	want := map[string][2]string{"a": {"smart", "smart"}, "b": {"smart", "smart"}, "c": {"off", "price_cap"}, "d": {"now", "smart"}, "e": {"smart", "manual"}, "f": {"price_cap", "price_cap"}}
	for k, v := range memory {
		var got string
		if err := db.sql.QueryRow(`SELECT value FROM runtime_state WHERE key=?`, k).Scan(&got); err != nil || got != v[1] {
			t.Errorf("%s: %s %v, ventet %s", k, got, err, v[1])
		}
	}
	vs, _ := db.ListVehicles()
	for _, v := range vs {
		if got := [2]string{string(v.ChargeMode), v.DefaultChargeMode}; got != want[v.ID] {
			t.Errorf("%s: %v, ventet %v", v.ID, got, want[v.ID])
		}
	}
	if len(vs) != 6 {
		t.Fatalf("%d biler", len(vs))
	}
}
