package ssl

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/agus-salim/tengine-panel/internal/config"
	"github.com/agus-salim/tengine-panel/internal/store"
	"github.com/agus-salim/tengine-panel/internal/system"
	"github.com/agus-salim/tengine-panel/internal/tengine"
)

type CertInfo struct {
	Domain    string    `json:"domain"`
	Installed bool      `json:"installed"`
	Issuer    string    `json:"issuer"`
	ExpiresAt time.Time `json:"expires_at"`
	DaysLeft  int       `json:"days_left"`
}

type Manager struct {
	cfg     *config.Config
	store   *store.Store
	tengine *tengine.Manager
}

func NewManager(cfg *config.Config, st *store.Store, tm *tengine.Manager) *Manager {
	return &Manager{cfg: cfg, store: st, tengine: tm}
}

func (m *Manager) CertbotInstalled() bool {
	_, err := exec.LookPath(m.cfg.CertbotBin)
	return err == nil
}

// GetCertInfo inspects the Let's Encrypt certificate for a domain if present.
func (m *Manager) GetCertInfo(domain string) CertInfo {
	info := CertInfo{Domain: domain}
	if err := tengine.ValidateDomain(domain); err != nil {
		return info
	}
	certPath := filepath.Join("/etc/letsencrypt/live", domain, "fullchain.pem")
	data, err := os.ReadFile(certPath)
	if err != nil {
		return info
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return info
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return info
	}
	info.Installed = true
	info.Issuer = cert.Issuer.CommonName
	info.ExpiresAt = cert.NotAfter
	info.DaysLeft = int(time.Until(cert.NotAfter).Hours() / 24)
	return info
}

// Issue obtains a Let's Encrypt certificate via webroot and enables HTTPS on the Tengine vhost.
func (m *Manager) Issue(domain, email string, forceHTTPS bool) (string, error) {
	if err := tengine.ValidateDomain(domain); err != nil {
		return "", err
	}
	if !m.CertbotInstalled() {
		return "", errors.New("certbot belum terpasang di server")
	}
	site, err := m.store.GetSiteByDomain(domain)
	if err != nil {
		return "", fmt.Errorf("situs %s tidak ditemukan di panel: %w", domain, err)
	}

	// Ensure .well-known/acme-challenge is accessible and vhost has ACME location (critical for reverse proxy sites)
	acmeDir := filepath.Join(site.RootPath, ".well-known", "acme-challenge")
	if err := os.MkdirAll(acmeDir, 0o755); err != nil {
		return "", err
	}
	if err := m.tengine.CreateOrUpdateSite(site); err != nil {
		return "", fmt.Errorf("gagal menyiapkan vhost untuk verifikasi SSL: %w", err)
	}

	args := []string{
		"certonly",
		"--webroot",
		"-w", site.RootPath,
		"-d", domain,
		"--non-interactive",
		"--agree-tos",
	}
	email = strings.TrimSpace(email)
	if email == "" {
		email = m.cfg.CertbotEmail
	}
	if email != "" {
		args = append(args, "-m", email)
	} else {
		args = append(args, "--register-unsafely-without-email")
	}

	out, err := system.RunCommand(90*time.Second, m.cfg.CertbotBin, args...)
	if err != nil {
		return out, fmt.Errorf("certbot gagal: %w", err)
	}

	site.SSLEnabled = true
	site.ForceHTTPS = forceHTTPS
	if err := m.tengine.CreateOrUpdateSite(site); err != nil {
		return out, fmt.Errorf("sertifikat terbit, namun gagal memperbarui vhost: %w", err)
	}
	return out, nil
}

// RenewAll renews all expiring certificates and reloads Tengine.
func (m *Manager) RenewAll() (string, error) {
	if !m.CertbotInstalled() {
		return "", errors.New("certbot belum terpasang di server")
	}
	out, err := system.RunCommand(120*time.Second, m.cfg.CertbotBin, "renew", "--non-interactive")
	if err != nil {
		return out, err
	}
	_ = m.tengine.Reload()
	return out, nil
}

// Revoke revokes a domain's certificate and disables SSL in its Tengine vhost.
func (m *Manager) Revoke(domain string) (string, error) {
	if err := tengine.ValidateDomain(domain); err != nil {
		return "", err
	}
	if !m.CertbotInstalled() {
		return "", errors.New("certbot belum terpasang di server")
	}
	certPath := filepath.Join("/etc/letsencrypt/live", domain, "fullchain.pem")
	out, err := system.RunCommand(60*time.Second, m.cfg.CertbotBin, "revoke", "--cert-path", certPath, "--non-interactive", "--delete-after-revoke")
	if err != nil {
		return out, err
	}
	if site, sErr := m.store.GetSiteByDomain(domain); sErr == nil {
		site.SSLEnabled = false
		site.ForceHTTPS = false
		_ = m.tengine.CreateOrUpdateSite(site)
	}
	return out, nil
}
