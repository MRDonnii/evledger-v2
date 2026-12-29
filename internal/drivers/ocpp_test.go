package drivers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestOCPPOnlyKnownBoxesAndRealStop(t *testing.T) {
	var logged atomic.Int32
	s := NewOCPPServer("", func(id string) bool { return id == "BOKS1" }, func(_, _, _, _ string) { logged.Add(1) })
	web := httptest.NewServer(nil)
	defer web.Close()
	web.Config.Handler = http.HandlerFunc(s.handleWS)
	url := "ws" + strings.TrimPrefix(web.URL, "http")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for i := 0; i < 5; i++ {
		if c, _, err := websocket.Dial(ctx, url+"/ocpp/FREMMED", nil); err == nil {
			_ = c.CloseNow()
			t.Fatal("en fremmed boks kom ind")
		}
	}
	if logged.Load() != 1 {
		t.Fatalf("%d linjer i loggen for samme fremmede boks", logged.Load())
	}

	box, _, err := websocket.Dial(ctx, url+"/ocpp/BOKS1", &websocket.DialOptions{Subprotocols: []string{"ocpp1.6"}})
	if err != nil {
		t.Fatal(err)
	}
	defer box.CloseNow()
	answer := atomic.Value{}
	answer.Store("Accepted")
	stops := make(chan float64, 4)
	replies := make(chan []json.RawMessage, 4)
	go func() { // Ladeboksen
		for {
			_, raw, err := box.Read(ctx)
			if err != nil {
				return
			}
			var f []json.RawMessage
			_ = json.Unmarshal(raw, &f)
			if string(f[0]) == "3" {
				replies <- f
				continue
			}
			var p map[string]any
			_ = json.Unmarshal(f[3], &p)
			if string(f[2]) == `"RemoteStopTransaction"` {
				stops <- p["transactionId"].(float64)
			}
			if a := answer.Load().(string); a != "" {
				_ = box.Write(ctx, websocket.MessageText, []byte(`[3,`+string(f[1])+`,{"status":"`+a+`"}]`))
			}
		}
	}()
	say := func(msg string) []json.RawMessage {
		_ = box.Write(ctx, websocket.MessageText, []byte(msg))
		return <-replies
	}
	stop := func() error {
		return s.SendCommand(ctx, "BOKS1", "RemoteStopTransaction", map[string]any{"transactionId": s.Transaction("BOKS1")})
	}
	if s.Transaction("BOKS1") != 0 {
		t.Fatal("ingen ladning endnu")
	}
	var got struct {
		TransactionID float64 `json:"transactionId"`
	}
	_ = json.Unmarshal(say(`[2,"a","StartTransaction",{"connectorId":1}]`)[2], &got)
	if got.TransactionID < 1000 || stop() != nil || <-stops != got.TransactionID {
		t.Fatalf("stoppet skal bruge ladningens eget nummer (%v)", got.TransactionID)
	}
	say(`[2,"b","StopTransaction",{"transactionId":1}]`)
	say(`[2,"c","MeterValues",{"connectorId":1,"transactionId":4711,"meterValue":[]}]`) // Var i gang før en genstart
	if stop() != nil || <-stops != 4711 {
		t.Fatal("en ladning fra før genstarten skal kunne stoppes")
	}
	answer.Store("Rejected")
	if err := stop(); err == nil || !strings.Contains(err.Error(), "nej") {
		t.Fatalf("et nej er ikke et ja: %v", err)
	}
}
