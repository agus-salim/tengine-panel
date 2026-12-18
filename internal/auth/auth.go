package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/agus-salim/tengine-panel/internal/store"
)

const (
	sessionCookieName = "tengine_panel_session"
	csrfCookieName    = "tengine_panel_csrf"
	sessionTTL        = 12 * time.Hour
)

type Session struct {
	Token     string
	Username  string
	Role      string
	CSRFToken string
	ExpiresAt time.Time
}

type rateEntry struct {
	failures int
	lockedTo time.Time
}

// Manager handles password verification, session cookies, CSRF protection, and login rate limiting.
type Manager struct {
	store    *store.Store
	mu       sync.RWMutex
	sessions map[string]*Session
	attempts map[string]*rateEntry
}

func NewManager(s *store.Store) *Manager {
	m := &Manager{
		store:    s,
		sessions: make(map[string]*Session),
		attempts: make(map[string]*rateEntry),
	}
	go m.cleanupLoop()
	return m
}

func (m *Manager) cleanupLoop() {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		m.mu.Lock()
		for k, s := range m.sessions {
			if now.After(s.ExpiresAt) {
				delete(m.sessions, k)
			}
		}
		for ip, r := range m.attempts {
			if now.After(r.lockedTo) && r.failures == 0 {
				delete(m.attempts, ip)
			}
		}
		m.mu.Unlock()
	}
}

// EnsureDefaultAdmin creates an initial admin user if no users exist yet.
// Returns the generated password if a new user was created, or empty string otherwise.
func (m *Manager) EnsureDefaultAdmin() (string, error) {
	count, err := m.store.CountUsers()
	if err != nil {
		return "", err
	}
	if count > 0 {
		return "", nil
	}
	pass, err := RandomToken(12)
	if err != nil {
		return "", err
	}
	hash, err := HashPassword(pass)
	if err != nil {
		return "", err
	}
	if err := m.store.CreateUser("admin", hash, "admin"); err != nil {
		return "", err
	}
	return pass, nil
}

func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password minimal 8 karakter")
	}
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}

func VerifyPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func RandomToken(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// Login authenticates a user and sets HttpOnly/SameSite session and CSRF cookies.
func (m *Manager) Login(w http.ResponseWriter, r *http.Request, username, password string) (*Session, error) {
	ip := ClientIP(r)
	now := time.Now()

	m.mu.Lock()
	entry, ok := m.attempts[ip]
	if ok && now.Before(entry.lockedTo) {
		m.mu.Unlock()
		return nil, errors.New("terlalu banyak percobaan login gagal, coba lagi beberapa menit")
	}
	m.mu.Unlock()

	user, err := m.store.GetUserByUsername(strings.TrimSpace(username))
	if err != nil || !VerifyPassword(user.PasswordHash, password) {
		m.mu.Lock()
		if m.attempts[ip] == nil {
			m.attempts[ip] = &rateEntry{}
		}
		m.attempts[ip].failures++
		if m.attempts[ip].failures >= 5 {
			m.attempts[ip].lockedTo = now.Add(5 * time.Minute)
			m.attempts[ip].failures = 0
		}
		m.mu.Unlock()
		m.store.AddAuditLog(username, "login", "panel", "failed", ip)
		return nil, errors.New("username atau password salah")
	}

	m.mu.Lock()
	delete(m.attempts, ip)
	m.mu.Unlock()

	token, err := RandomToken(32)
	if err != nil {
		return nil, err
	}
	csrf, err := RandomToken(24)
	if err != nil {
		return nil, err
	}

	sess := &Session{
		Token:     token,
		Username:  user.Username,
		Role:      user.Role,
		CSRFToken: csrf,
		ExpiresAt: now.Add(sessionTTL),
	}

	m.mu.Lock()
	m.sessions[token] = sess
	m.mu.Unlock()

	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
		Expires:  sess.ExpiresAt,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    csrf,
		Path:     "/",
		HttpOnly: false, // readable by JS for X-CSRF-Token header
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
		Expires:  sess.ExpiresAt,
	})

	m.store.AddAuditLog(user.Username, "login", "panel", "ok", ip)
	return sess, nil
}

func (m *Manager) Logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil {
		m.mu.Lock()
		delete(m.sessions, c.Value)
		m.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name:   csrfCookieName,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	})
}

func (m *Manager) GetSession(r *http.Request) *Session {
	c, err := r.Cookie(sessionCookieName)
	if err != nil || c.Value == "" {
		return nil
	}
	m.mu.RLock()
	sess := m.sessions[c.Value]
	m.mu.RUnlock()
	if sess == nil || time.Now().After(sess.ExpiresAt) {
		return nil
	}
	return sess
}

// RequireAuth wraps an http.Handler to enforce valid session and CSRF validation on mutating requests.
func (m *Manager) RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sess := m.GetSession(r)
		if sess == nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			token := r.Header.Get("X-CSRF-Token")
			if token == "" {
				token = r.FormValue("csrf_token")
			}
			if subtle.ConstantTimeCompare([]byte(token), []byte(sess.CSRFToken)) != 1 {
				http.Error(w, "invalid CSRF token", http.StatusForbidden)
				return
			}
		}

		next(w, r)
	}
}
