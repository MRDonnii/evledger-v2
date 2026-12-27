package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/MRDonnii/evledger-v2/internal/domain"
	"github.com/MRDonnii/evledger-v2/internal/store"
	"golang.org/x/crypto/scrypt"
)

const (
	SessionCookieName       = "evledger_v2_session"
	LegacySessionCookieName = "evledger_session"
	SessionTTL              = 14 * 24 * time.Hour
)

// HashPassword bruger nøjagtig samme scrypt-format som v1 (scrypt$salt_hex$dk_hex).
func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scrypt$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

// VerifyPassword verificerer både v1- og v2-scrypt-hashes i konstant tid.
func VerifyPassword(password, stored string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "scrypt" {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(parts[2])
	if err != nil {
		return false
	}
	actual, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, len(expected))
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

// SHA256Hex bruges til session-tokens og Bearer API-nøgler (100 % kompatibel med v1).
func SHA256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func RandomToken(bytesLen int) (string, error) {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

type failState struct {
	count int
	last  time.Time
}

// Manager håndterer login, sessioner, API-nøgler, roller og brute-force throttling.
type Manager struct {
	db       *store.DB
	mu       sync.Mutex
	failures map[string]failState
}

func NewManager(db *store.DB) *Manager {
	return &Manager{
		db:       db,
		failures: make(map[string]failState),
	}
}

func (m *Manager) waitDuration(keys []string) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	var maxWait time.Duration
	for _, k := range keys {
		st, ok := m.failures[k]
		if !ok {
			continue
		}
		if now.Sub(st.last) > 30*time.Minute {
			delete(m.failures, k)
			continue
		}
		if st.count <= 5 {
			continue
		}
		delay := 30 * time.Second * time.Duration(1<<min(st.count-6, 5))
		if delay > 15*time.Minute {
			delay = 15 * time.Minute
		}
		rem := st.last.Add(delay).Sub(now)
		if rem > maxWait {
			maxWait = rem
		}
	}
	return maxWait
}

func (m *Manager) recordFailure(keys []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	for _, k := range keys {
		st := m.failures[k]
		if now.Sub(st.last) > 30*time.Minute {
			st.count = 0
		}
		st.count++
		st.last = now
		m.failures[k] = st
	}
}

func (m *Manager) resetFailures(keys []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		delete(m.failures, k)
	}
}

var (
	ErrThrottled      = errors.New("for mange loginforsøg – prøv igen om lidt")
	ErrInvalidCreds   = errors.New("forkert brugernavn eller adgangskode")
	ErrUnauthenticated = errors.New("login påkrævet")
)

func (m *Manager) Login(username, password, clientIP string) (*domain.User, string, error) {
	uNorm := strings.ToLower(strings.TrimSpace(username))
	keys := []string{"u:" + uNorm, "ip:" + clientIP}
	if w := m.waitDuration(keys); w > 0 {
		return nil, "", fmt.Errorf("%w (%ds)", ErrThrottled, int(w.Seconds())+1)
	}
	user, err := m.db.GetUserByUsername(uNorm)
	if err != nil || user == nil || !VerifyPassword(password, user.PasswordHash) {
		m.recordFailure(keys)
		return nil, "", ErrInvalidCreds
	}
	m.resetFailures(keys)
	rawToken, err := RandomToken(32)
	if err != nil {
		return nil, "", err
	}
	if err := m.db.CreateSession(SHA256Hex(rawToken), user.ID, time.Now().UTC().Add(SessionTTL)); err != nil {
		return nil, "", err
	}
	return user, rawToken, nil
}

func (m *Manager) SetupFirstAdmin(username, password, displayName string) (*domain.User, string, error) {
	has, err := m.db.HasUsers()
	if err != nil {
		return nil, "", err
	}
	if has {
		return nil, "", errors.New("administrator er allerede oprettet")
	}
	uNorm := strings.ToLower(strings.TrimSpace(username))
	if uNorm == "" || len(password) < 6 {
		return nil, "", errors.New("brugernavn kræves og adgangskode skal være mindst 6 tegn")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, "", err
	}
	idTok, _ := RandomToken(8)
	if displayName == "" {
		displayName = uNorm
	}
	u := domain.User{
		ID:           idTok,
		Username:     uNorm,
		PasswordHash: hash,
		Role:         "admin",
		DisplayName:  displayName,
		CreatedAt:    time.Now().UTC(),
	}
	if err := m.db.CreateUser(u); err != nil {
		return nil, "", err
	}
	rawToken, err := RandomToken(32)
	if err != nil {
		return nil, "", err
	}
	if err := m.db.CreateSession(SHA256Hex(rawToken), u.ID, time.Now().UTC().Add(SessionTTL)); err != nil {
		return nil, "", err
	}
	return &u, rawToken, nil
}

func (m *Manager) ResolveRequest(r *http.Request) *domain.User {
	// 1. Bearer API-nøgle (iOS app, Home Assistant, scripts, AI-agenter)
	authz := r.Header.Get("Authorization")
	if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		raw := strings.TrimSpace(authz[7:])
		if raw != "" {
			if ak, err := m.db.GetAPIKeyByHash(SHA256Hex(raw)); err == nil && ak != nil {
				_ = m.db.TouchAPIKey(ak.ID)
				return &domain.User{
					ID:          "apikey:" + ak.ID,
					Username:    ak.Name,
					Role:        ak.Role,
					DisplayName: ak.Name,
				}
			}
		}
	}

	// 2. HTTP-only session cookie (accepter både v2- og v1-cookie-navn til iOS-app & kompatibilitet)
	for _, name := range []string{SessionCookieName, LegacySessionCookieName} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			if u, err := m.db.GetUserBySessionHash(SHA256Hex(c.Value)); err == nil && u != nil {
				return u
			}
		}
	}
	return nil
}

func (m *Manager) CreateAPIKey(name, role string) (*domain.APIKey, string, error) {
	switch role {
	case "admin", "family", "guest", "agent":
	default:
		return nil, "", errors.New("ugyldig rolle til API-nøgle")
	}
	randPart, err := RandomToken(28)
	if err != nil {
		return nil, "", err
	}
	raw := "evl_" + randPart
	id, _ := RandomToken(8)
	ak := domain.APIKey{
		ID:        id,
		Name:      strings.TrimSpace(name),
		KeyHash:   SHA256Hex(raw),
		Prefix:    raw[:10],
		Role:      role,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if ak.Name == "" {
		ak.Name = "API-nøgle"
	}
	if err := m.db.InsertAPIKey(ak); err != nil {
		return nil, "", err
	}
	return &ak, raw, nil
}

func (m *Manager) Logout(r *http.Request) {
	for _, name := range []string{SessionCookieName, LegacySessionCookieName} {
		if c, err := r.Cookie(name); err == nil && c.Value != "" {
			_ = m.db.DeleteSession(SHA256Hex(c.Value))
		}
	}
}

func (m *Manager) CreateUser(username, password, role, displayName, rfidTag string) (*domain.User, error) {
	uNorm := strings.ToLower(strings.TrimSpace(username))
	if uNorm == "" || len(password) < 6 {
		return nil, errors.New("brugernavn kræves og adgangskode skal være mindst 6 tegn")
	}
	switch role {
	case "admin", "family", "guest":
	default:
		role = "family"
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	idTok, _ := RandomToken(8)
	if strings.TrimSpace(displayName) == "" {
		displayName = uNorm
	}
	u := domain.User{
		ID:           idTok,
		Username:     uNorm,
		PasswordHash: hash,
		Role:         role,
		DisplayName:  strings.TrimSpace(displayName),
		RFIDTag:      strings.TrimSpace(rfidTag),
		CreatedAt:    time.Now().UTC(),
	}
	if err := m.db.CreateUser(u); err != nil {
		return nil, err
	}
	return &u, nil
}
