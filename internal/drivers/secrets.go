package drivers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// SecretsFile holder dekrypterede lokal-credentials i /data/secrets.json (chmod 0600).
// Filen ligger kun på serverens datavolumen og committes aldrig til git.
type SecretsFile struct {
	HAURL    string                    `json:"ha_url,omitempty"`
	HAToken  string                    `json:"ha_token,omitempty"`
	Chargers map[string]map[string]any `json:"chargers,omitempty"`
	Vehicles map[string]map[string]any `json:"vehicles,omitempty"`
}

// SecretsStore er en trådsikker wrapper omkring /data/secrets.json med atomisk skrivning (0600).
type SecretsStore struct {
	mu   sync.RWMutex
	path string
	data SecretsFile
}

func LoadSecrets(dataDir string) *SecretsStore {
	path := filepath.Join(dataDir, "secrets.json")
	ss := &SecretsStore{
		path: path,
		data: SecretsFile{
			Chargers: map[string]map[string]any{},
			Vehicles: map[string]map[string]any{},
		},
	}
	raw, err := os.ReadFile(path)
	if err == nil && len(raw) > 0 {
		var parsed SecretsFile
		if json.Unmarshal(raw, &parsed) == nil {
			if parsed.Chargers == nil {
				parsed.Chargers = map[string]map[string]any{}
			}
			if parsed.Vehicles == nil {
				parsed.Vehicles = map[string]map[string]any{}
			}
			ss.data = parsed
		}
	}
	return ss
}

func (s *SecretsStore) HA() (url, token string) {
	if s == nil {
		return "", ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.data.HAURL, s.data.HAToken
}

func (s *SecretsStore) UpdateHA(url, token string, clearToken bool) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.HAURL = url
	if clearToken {
		s.data.HAToken = ""
	} else if token != "" {
		s.data.HAToken = token
	}
	return s.saveLocked()
}

func (s *SecretsStore) UpdateChargerConfig(id string, cfg map[string]any) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Chargers == nil {
		s.data.Chargers = map[string]map[string]any{}
	}
	cur := s.data.Chargers[id]
	if cur == nil {
		cur = map[string]any{}
	}
	for k, v := range cfg {
		if str, ok := v.(string); ok && str == "" && (k == "password" || k == "token") {
			continue
		}
		cur[k] = v
	}
	s.data.Chargers[id] = cur
	return s.saveLocked()
}

func (s *SecretsStore) DeleteChargerConfig(id string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Chargers, id)
	return s.saveLocked()
}

func (s *SecretsStore) DeleteVehicleConfig(id string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data.Vehicles, id)
	return s.saveLocked()
}

func (s *SecretsStore) ChargerConfig(id string) map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	src, ok := s.data.Chargers[id]
	if !ok {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (s *SecretsStore) VehicleConfig(id string) map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	src, ok := s.data.Vehicles[id]
	if !ok {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (s *SecretsStore) UpdateVehicleConfig(id string, cfg map[string]any) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.Vehicles == nil {
		s.data.Vehicles = map[string]map[string]any{}
	}
	cp := make(map[string]any, len(cfg))
	for k, v := range cfg {
		cp[k] = v
	}
	s.data.Vehicles[id] = cp
	return s.saveLocked()
}

func (s *SecretsStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(s.path), 0o700)
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func cfgString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok && s != "" {
				return s
			}
		}
	}
	return ""
}

func cfgFloat(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			switch t := v.(type) {
			case float64:
				return t
			case int:
				return float64(t)
			case int64:
				return float64(t)
			}
		}
	}
	return 0
}
