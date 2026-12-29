package drivers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/coder/websocket"
)

type ocppConn struct {
	cpID        string
	protocol    string
	ws          *websocket.Conn
	writeMu     sync.Mutex
	telemetry   domain.ChargerTelemetry
	txID        int
	connectedAt time.Time
	waiting     map[string]chan string // Vores egne kommandoer, der venter på svar
}

// OCPPServer er v2's indbyggede OCPP 1.6J WebSocket-server i sin egen goroutine-pulje.
type OCPPServer struct {
	addr    string
	known   func(cpID string) bool // Kun ladebokse, der er oprettet, må forbinde
	refused map[string]bool
	mu      sync.RWMutex
	conns   map[string]*ocppConn
	onEvent func(cat, sev, cpID, msg string)
	srv     *http.Server
}

// NewOCPPServer tager kun imod de ladebokse, known siger ja til. Alle andre på netværket bliver afvist.
func NewOCPPServer(addr string, known func(cpID string) bool, onEvent func(cat, sev, cpID, msg string)) *OCPPServer {
	return &OCPPServer{
		addr:    addr,
		known:   known,
		refused: make(map[string]bool),
		conns:   make(map[string]*ocppConn),
		onEvent: onEvent,
	}
}

func (s *OCPPServer) Start(ctx context.Context) error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleWS)
	s.srv = &http.Server{
		Addr:              s.addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		_ = s.srv.Shutdown(shutCtx)
	}()
	go func() {
		_ = s.srv.ListenAndServe()
	}()
	return nil
}

func (s *OCPPServer) ConnectedIDs() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.conns))
	for id := range s.conns {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

func (s *OCPPServer) Telemetry(cpID string) (domain.ChargerTelemetry, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.conns[cpID]
	if !ok {
		return domain.ChargerTelemetry{ChargerID: cpID, State: domain.ChargerOffline, Online: false}, false
	}
	return c.telemetry, true
}

func (s *OCPPServer) SendCommand(ctx context.Context, cpID, action string, payload map[string]any) error {
	s.mu.RLock()
	c, ok := s.conns[cpID]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("OCPP-lader %s er ikke forbundet", cpID)
	}
	msgID := fmt.Sprintf("v2-%d", time.Now().UnixNano())
	frame, err := json.Marshal([]any{2, msgID, action, payload})
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	wCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	answer := make(chan string, 1)
	s.mu.Lock()
	c.waiting[msgID] = answer
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(c.waiting, msgID)
		s.mu.Unlock()
	}()
	err = c.ws.Write(wCtx, websocket.MessageText, frame)
	c.writeMu.Unlock()
	if err != nil {
		return err
	}
	select {
	case status := <-answer:
		if status != "Accepted" && status != "Scheduled" {
			return fmt.Errorf("ladeboksen sagde nej (%s)", status)
		}
		return nil
	case <-wCtx.Done():
		return fmt.Errorf("ladeboksen svarede ikke")
	}
}

// Transaction er nummeret på den ladning, der er i gang. Det skal med, når den skal stoppes.
func (s *OCPPServer) Transaction(cpID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if c := s.conns[cpID]; c != nil {
		return c.txID
	}
	return 0
}

// refuse skriver kun én linje i loggen pr. ukendt ladeboks, så ingen kan fylde den.
func (s *OCPPServer) refuse(cpID string) {
	if len(cpID) > 40 {
		return
	}
	s.mu.Lock()
	seen := s.refused[cpID] || len(s.refused) >= 20
	if !seen {
		s.refused[cpID] = true
	}
	s.mu.Unlock()
	if !seen {
		s.log("warn", cpID, "En ukendt ladeboks prøvede at forbinde. Er den din, så opret den under Ladere med samme id.")
	}
}

func (s *OCPPServer) handleWS(w http.ResponseWriter, r *http.Request) {
	cpID := strings.Trim(strings.TrimPrefix(r.URL.Path, "/ocpp/"), "/")
	if cpID == "" {
		http.Error(w, "mangler chargepoint id", http.StatusBadRequest)
		return
	}
	if s.known != nil && !s.known(cpID) {
		s.refuse(cpID)
		http.Error(w, "ukendt ladeboks", http.StatusForbidden)
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		Subprotocols:       []string{"ocpp1.6"}, // Kommandoerne findes kun i den udgave
		InsecureSkipVerify: true,
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()

	proto := ws.Subprotocol()
	if proto == "" {
		proto = "ocpp1.6"
	}

	conn := &ocppConn{
		cpID:        cpID,
		protocol:    proto,
		ws:          ws,
		connectedAt: time.Now().UTC(),
		waiting:     make(map[string]chan string),
		telemetry: domain.ChargerTelemetry{
			ChargerID:    cpID,
			State:        domain.ChargerReady,
			Online:       true,
			ActivePhases: 3,
			UpdatedAt:    time.Now().UTC(),
		},
	}

	s.mu.Lock()
	s.conns[cpID] = conn
	s.mu.Unlock()
	s.log("info", cpID, fmt.Sprintf("OCPP-lader forbundet (%s)", proto))

	defer func() {
		s.mu.Lock()
		if cur, ok := s.conns[cpID]; ok && cur == conn {
			delete(s.conns, cpID)
		}
		s.mu.Unlock()
		s.log("warn", cpID, "OCPP-lader afbrudt")
	}()

	ctx := r.Context()
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		s.handleFrame(ctx, conn, data)
	}
}

func (s *OCPPServer) handleFrame(ctx context.Context, c *ocppConn, raw []byte) {
	var frame []json.RawMessage
	if err := json.Unmarshal(raw, &frame); err != nil || len(frame) < 3 {
		return
	}
	var msgType int
	var msgID, action string
	if json.Unmarshal(frame[0], &msgType) != nil {
		return
	}
	_ = json.Unmarshal(frame[1], &msgID)
	if msgType == 3 || msgType == 4 { // Svar på en af vores egne kommandoer
		status := "fejl"
		if msgType == 3 {
			var res struct {
				Status string `json:"status"`
			}
			_ = json.Unmarshal(frame[2], &res)
			status = res.Status
		}
		s.mu.Lock()
		if ch := c.waiting[msgID]; ch != nil {
			select {
			case ch <- status:
			default:
			}
		}
		s.mu.Unlock()
		return
	}
	if msgType != 2 || len(frame) < 4 {
		return
	}
	_ = json.Unmarshal(frame[2], &action)
	var payload map[string]any
	_ = json.Unmarshal(frame[3], &payload)

	now := time.Now().UTC()
	var reply map[string]any

	s.mu.Lock()
	c.telemetry.Online = true
	c.telemetry.UpdatedAt = now
	switch action {
	case "BootNotification":
		reply = map[string]any{"status": "Accepted", "currentTime": now.Format(time.RFC3339), "interval": 60}
	case "Heartbeat":
		reply = map[string]any{"currentTime": now.Format(time.RFC3339)}
	case "Authorize":
		if idTag, ok := payload["idTag"].(string); ok && idTag != "" {
			c.telemetry.RFIDTag = idTag
		}
		reply = map[string]any{"idTagInfo": map[string]any{"status": "Accepted"}}
	case "StatusNotification":
		st := strings.ToLower(fmt.Sprint(payload["status"]))
		if st == "" {
			st = strings.ToLower(fmt.Sprint(payload["connectorStatus"]))
		}
		switch st {
		case "available":
			c.telemetry.State = domain.ChargerDisconnected
			c.telemetry.PowerW = 0
			c.telemetry.CurrentA = 0
		case "preparing":
			c.telemetry.State = domain.ChargerReady
		case "charging":
			c.telemetry.State = domain.ChargerCharging
		case "suspendedevse", "suspendedev":
			c.telemetry.State = domain.ChargerPaused
			c.telemetry.PowerW = 0
		case "finishing":
			c.telemetry.State = domain.ChargerComplete
			c.telemetry.PowerW = 0
		case "faulted":
			c.telemetry.State = domain.ChargerFault
			c.telemetry.FaultMessage = fmt.Sprint(payload["errorCode"])
		}
		reply = map[string]any{}
	case "StartTransaction":
		c.txID = int(now.Unix()) // Et nyt nummer hver gang, også efter en genstart
		c.telemetry.State = domain.ChargerCharging
		reply = map[string]any{"transactionId": c.txID, "idTagInfo": map[string]any{"status": "Accepted"}}
	case "StopTransaction":
		c.txID = 0
		c.telemetry.State = domain.ChargerPaused
		c.telemetry.PowerW = 0
		c.telemetry.CurrentA = 0
		reply = map[string]any{"idTagInfo": map[string]any{"status": "Accepted"}}
	case "MeterValues":
		if tx, ok := payload["transactionId"].(float64); ok && tx > 0 {
			c.txID = int(tx) // Så en ladning, der var i gang før en genstart, også kan stoppes
		}
		parseMeterValues(payload, &c.telemetry)
		reply = map[string]any{}
	default:
		reply = map[string]any{}
	}
	s.mu.Unlock()

	out, err := json.Marshal([]any{3, msgID, reply})
	if err != nil {
		return
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	wCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_ = c.ws.Write(wCtx, websocket.MessageText, out)
}

func parseMeterValues(payload map[string]any, tel *domain.ChargerTelemetry) {
	mvs, ok := payload["meterValue"].([]any)
	if !ok {
		return
	}
	for _, mv := range mvs {
		m, ok := mv.(map[string]any)
		if !ok {
			continue
		}
		samples, ok := m["sampledValue"].([]any)
		if !ok {
			continue
		}
		for _, sv := range samples {
			sm, ok := sv.(map[string]any)
			if !ok {
				continue
			}
			meas := strings.ToLower(fmt.Sprint(sm["measurand"]))
			val, err := strconv.ParseFloat(fmt.Sprint(sm["value"]), 64)
			if err != nil {
				continue
			}
			unit := strings.ToLower(fmt.Sprint(sm["unit"]))
			switch {
			case strings.Contains(meas, "power.active.import"):
				if unit == "kw" {
					val *= 1000
				}
				tel.PowerW = val
			case strings.Contains(meas, "current.import"):
				if val > tel.CurrentA {
					tel.CurrentA = val
				}
			case strings.Contains(meas, "energy.active.import"):
				if unit == "wh" || unit == "" {
					val /= 1000
				}
				tel.EnergyKwh = val
			}
		}
	}
}

func (s *OCPPServer) log(sev, cpID, msg string) {
	if s.onEvent != nil {
		s.onEvent("ocpp", sev, cpID, msg)
	}
}
