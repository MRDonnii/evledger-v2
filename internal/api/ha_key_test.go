package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/drivers"
	"github.com/MRDonnii/evledger-v2/internal/engine"
)

// Skifter adressen til Home Assistant, må den gemte nøgle ikke følge med til den nye adresse.
func TestSavedKeyStaysWithItsAddress(t *testing.T) {
	r := newRig(t, nil)
	sec := drivers.LoadSecrets(t.TempDir())
	if err := sec.UpdateHA("http://192.0.2.1:8123", "hemmelig", false); err != nil {
		t.Fatal(err)
	}
	r.srv.eng = engine.New(r.db, nil, 0, nil, sec)
	save := func(body string) int {
		rec := httptest.NewRecorder()
		r.srv.handlePatchFullSettings(rec, httptest.NewRequest("PATCH", "/api/settings", strings.NewReader(body)), &domain.User{Username: "t", Role: "admin"})
		return rec.Code
	}
	for _, c := range []struct {
		body string
		code int
		url  string
	}{
		{`{"ha_url":"http://192.0.2.9:8123","site":"x"}`, 400, "http://192.0.2.1:8123"},
		{`{"ha_url":"http://192.0.2.1:8123/"}`, 200, "http://192.0.2.1:8123"},
		{`{"ha_url":"http://192.0.2.9:8123","ha_token":"ny"}`, 200, "http://192.0.2.9:8123"},
	} {
		code := save(c.body)
		if url, _ := sec.HA(); code != c.code || url != c.url {
			t.Fatalf("%s gav %d og %s", c.body, code, url)
		}
	}
}
