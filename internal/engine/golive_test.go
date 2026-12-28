package engine

import (
	"context"
	"math"
	"testing"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
)

func golive(t *testing.T) (*night, []domain.PriceSlot) {
	prices := nightPrices(3)
	// billigst omkring 02:45-03:30
	for i := range prices {
		s := prices[i].Start.In(cph)
		if s.Day() == 29 && (s.Hour() < 6) {
			prices[i].Price = 0.9
			if (s.Hour() == 2 && s.Minute() >= 45) || (s.Hour() == 3 && s.Minute() < 45) {
				prices[i].Price = 0.2
			}
		}
	}
	n := newNight(t, at(29, 0, 30), fakeCar{soc: 90}, prices, func(v *domain.Vehicle) { v.APIDriver = "tesla_owner" })
	if err := n.db.SaveVehicle(domain.Vehicle{ID: "bil2", Name: "Anden", CapacityKwh: 60, ChargeMode: domain.ModeSmart, DefaultChargeMode: "smart", TargetSoc: 80, ReadyBy: "07:00", APIDriver: "manual"}); err != nil {
		t.Fatal(err)
	}
	n.every = 100 * 365 * 24 * 3600 * 1e9 // bilen sover: procenten læses aldrig igen
	n.seenAt = n.now
	n.box.plugIn()
	return n, prices
}

func TestGoLiveRestarts(t *testing.T) {
	n, prices := golive(t)
	done := map[string]bool{}
	n.until(at(29, 6, 15), func() {
		for _, k := range []string{"02:44:00", "02:50:00"} {
			if n.now.In(cph).Format("15:04:05") == k && !done[k] {
				done[k] = true
				n.boot(prices)
			}
		}
	})
	t.Log(n.dump())
	if n.box.starts != 1 || n.box.stops != 0 || math.Floor(n.box.car.soc) < 100 {
		t.Fatalf("starter=%d stop=%d soc=%.1f", n.box.starts, n.box.stops, n.box.car.soc)
	}
}

func TestGoLiveRaceAPI(t *testing.T) {
	n, prices := golive(t)
	_ = prices
	n.tick()
	stop := make(chan struct{})
	done := make(chan struct{})
	for _, f := range []func(){
		func() { n.eng.UserChoseMode("bil") },
		func() { n.eng.State(); n.eng.Prices(); n.eng.CO2Now() },
		func() { n.eng.ReloadCharger("boks") },
		func() { c := n.eng.Subscribe(); n.eng.Unsubscribe(c) },
		func() { _ = n.eng.SyncVehicle(context.Background(), "bil", false, "x") },
		func() { n.eng.GuestState() },
	} {
		f := f
		go func() {
			for {
				select {
				case <-stop:
					done <- struct{}{}
					return
				default:
					f()
					time.Sleep(3 * time.Millisecond)
				}
			}
		}()
	}
	n.until(at(29, 4, 30))
	close(stop)
	for i := 0; i < 6; i++ {
		<-done
	}
	t.Log(n.box.starts, n.box.stops, n.box.car.soc)
}
