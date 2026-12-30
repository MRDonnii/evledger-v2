package drivers

import (
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func TestFormatShortDanishAddress(t *testing.T) {
	cases := []struct {
		name string
		addr nominatimAddress
		want string
	}{
		{
			name: "vej og husnummer",
			addr: nominatimAddress{Road: "Hovedgaden", HouseNumber: "12", City: "Randers"},
			want: "Hovedgaden 12",
		},
		{
			name: "vej uden husnummer med by",
			addr: nominatimAddress{Road: "Fjordvej", Town: "Aarhus"},
			want: "Fjordvej, Aarhus",
		},
		{
			name: "gaagade med nummer",
			addr: nominatimAddress{Pedestrian: "Torvegade", HouseNumber: "4", City: "Odense"},
			want: "Torvegade 4",
		},
		{
			name: "kun vej",
			addr: nominatimAddress{Road: "Nordhavnsvej"},
			want: "Nordhavnsvej",
		},
		{
			name: "kun forstad eller by",
			addr: nominatimAddress{Suburb: "Midtbyen", Municipality: "Randers"},
			want: "Midtbyen",
		},
		{
			name: "tom adresse",
			addr: nominatimAddress{},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatShortDanishAddress(tc.addr); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTeslaOwnerSettleWindowTTL(t *testing.T) {
	boolPtr := func(b bool) *bool { return &b }
	mk := func(awake bool, shift string, locked *bool, trunk, doors bool) *VehiclePollResult {
		return &VehiclePollResult{
			Online: awake,
			Awake:  awake,
			ReadAt: time.Now(),
			Telemetry: domain.VehicleTelemetry{
				Awake:      awake,
				ShiftState: shift,
				Locked:     locked,
				Details: &domain.VehicleDetails{
					TrunkOpen: trunk,
					DoorFL:    doors,
				},
			},
		}
	}

	cli := NewTeslaOwnerClient("veh1", nil, nil)
	now := time.Now()

	// 1. Kører -> 5s
	drv := mk(true, "D", boolPtr(true), false, false)
	cli.cached = drv
	cli.updateSettleWindowLocked(nil, drv, now)
	if got := cli.ttlLocked(); got != drivingPollTTL {
		t.Fatalf("driving: got %v, want %v", got, drivingPollTTL)
	}

	// 2. Lige parkeret (P, ulåst, åbent bagagerum) -> 15s settle-polling
	parkedOpen := mk(true, "P", boolPtr(false), true, false)
	cli.cached = parkedOpen
	cli.updateSettleWindowLocked(drv, parkedOpen, now)
	if got := cli.ttlLocked(); got != settlePollTTL {
		t.Fatalf("parked open trunk: got %v, want %v", got, settlePollTTL)
	}

	// 3. Bagagerum lukket, stadig ulåst (tilstand ændret -> fornyer settle-vindue) -> 15s
	parkedUnlocked := mk(true, "P", boolPtr(false), false, false)
	cli.cached = parkedUnlocked
	cli.updateSettleWindowLocked(parkedOpen, parkedUnlocked, now)
	if got := cli.ttlLocked(); got != settlePollTTL {
		t.Fatalf("parked unlocked: got %v, want %v", got, settlePollTTL)
	}

	// 4. Efter 3 min uændret ulåst -> skifter til 45s rolig efter-polling (fanger længere ud-/indstigning)
	cli.settleFastUntil = now.Add(-1 * time.Second)
	cli.updateSettleWindowLocked(parkedUnlocked, parkedUnlocked, now)
	if got := cli.ttlLocked(); got != settleSlowTTL {
		t.Fatalf("3-15m unlocked: got %v, want %v", got, settleSlowTTL)
	}

	// 5. Efter 15+ min uændret ulåst -> falder tilbage til 5m (ingen batteridræn)
	cli.settleUntil = now.Add(-1 * time.Second)
	cli.updateSettleWindowLocked(parkedUnlocked, parkedUnlocked, now)
	if got := cli.ttlLocked(); got != parkedPollTTL {
		t.Fatalf("unchanged unlocked after 15m: got %v, want %v", got, parkedPollTTL)
	}

	// 6. Bilen låses og alt er lukket -> 5m med det samme
	parkedLocked := mk(true, "P", boolPtr(true), false, false)
	cli.cached = parkedLocked
	cli.settleFastUntil = now.Add(2 * time.Minute)
	cli.settleUntil = now.Add(10 * time.Minute)
	cli.updateSettleWindowLocked(parkedUnlocked, parkedLocked, now)
	if got := cli.ttlLocked(); got != parkedPollTTL {
		t.Fatalf("locked & closed: got %v, want %v", got, parkedPollTTL)
	}
	if !cli.settleFastUntil.IsZero() || !cli.settleUntil.IsZero() {
		t.Fatalf("expected settle windows to be cleared when locked & closed")
	}
}
