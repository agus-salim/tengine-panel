package tengine

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/agus-salim/tengine-panel/internal/config"
	"github.com/agus-salim/tengine-panel/internal/store"
	"github.com/agus-salim/tengine-panel/internal/system"
)

var domainRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(\.[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)+$`)

type Manager struct {
	cfg   *config.Config
	store *store.Store
}

func NewManager(cfg *config.Config, st *store.Store) *Manager {
	return &Manager{cfg: cfg, store: st}
}

func ValidateDomain(domain string) error {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if len(domain) > 253 || !domainRe.MatchString(domain) {
		return fmt.Errorf("nama domain tidak valid: %q", domain)
	}
	return nil
}

func (m *Manager) resolveBinary() string {
	if _, err := exec.LookPath(m.cfg.TengineBin); err == nil {
		return m.cfg.TengineBin
	}
	if _, err := exec.LookPath("nginx"); err == nil {
		return "nginx"
	}
	return m.cfg.TengineBin
}

func (m *Manager) resolveServiceName() string {
	if system.CheckService("tengine").State != "not-found" {
		return "tengine"
	}
	return "nginx"
}

// TestConfig runs `tengine -t` (or `nginx -t`) to validate configuration syntax.
func (m *Manager) TestConfig() (string, error) {
	bin := m.resolveBinary()
	return system.RunCommand(10*time.Second, bin, "-t")
}

// Reload validates configuration first, then reloads Tengine via systemd.
func (m *Manager) Reload() error {
	if out, err := m.TestConfig(); err != nil {
		return fmt.Errorf("konfigurasi tidak valid: %v (%s)", err, out)
	}
	return system.ControlService(m.resolveServiceName(), "reload")
}

// CreateOrUpdateSite provisions the webroot, writes the vhost config, tests syntax, and reloads Tengine.
func (m *Manager) CreateOrUpdateSite(site *store.Site) error {
	site.Domain = strings.TrimSpace(strings.ToLower(site.Domain))
	if err := ValidateDomain(site.Domain); err != nil {
		return err
	}
	if site.RootPath == "" {
		site.RootPath = filepath.Join(m.cfg.WebRootBase, site.Domain, "public")
	}
	cleanRoot := filepath.Clean(site.RootPath)
	if !strings.HasPrefix(cleanRoot, filepath.Clean(m.cfg.WebRootBase)) {
		return errors.New("root path harus berada di dalam direktori web root yang diizinkan")
	}
	site.RootPath = cleanRoot

	if err := os.MkdirAll(site.RootPath, 0o755); err != nil {
		return fmt.Errorf("gagal membuat direktori root: %w", err)
	}
	m.createDefaultIndex(site)
	_, _ = system.RunCommand(5*time.Second, "chown", "-R", "www-data:www-data", filepath.Dir(site.RootPath))

	if err := os.MkdirAll(m.cfg.TengineSitesDir, 0o755); err != nil {
		return fmt.Errorf("gagal membuat sites-available: %w", err)
	}
	if err := os.MkdirAll(m.cfg.TengineSitesEn, 0o755); err != nil {
		return fmt.Errorf("gagal membuat sites-enabled: %w", err)
	}

	confPath := filepath.Join(m.cfg.TengineSitesDir, site.Domain+".conf")
	enPath := filepath.Join(m.cfg.TengineSitesEn, site.Domain+".conf")

	prevConf, hadPrev := readFileIfExists(confPath)

	vhost := m.RenderVHost(site)
	if err := os.WriteFile(confPath, []byte(vhost), 0o644); err != nil {
		return fmt.Errorf("gagal menulis vhost: %w", err)
	}

	if site.Enabled {
		_ = os.Remove(enPath)
		if err := os.Symlink(confPath, enPath); err != nil {
			_ = os.WriteFile(enPath, []byte(vhost), 0o644)
		}
	} else {
		_ = os.Remove(enPath)
	}

	if out, err := m.TestConfig(); err != nil {
		// Rollback on syntax failure
		if hadPrev {
			_ = os.WriteFile(confPath, prevConf, 0o644)
		} else {
			_ = os.Remove(confPath)
			_ = os.Remove(enPath)
		}
		return fmt.Errorf("uji konfigurasi Tengine gagal (rollback dilakukan): %v\n%s", err, out)
	}

	_ = system.ControlService(m.resolveServiceName(), "reload")
	return m.store.UpsertSite(site)
}

// DeleteSite removes vhost symlinks/files, reloads Tengine, and deletes metadata.
// Optionally deletes webroot if removeFiles is true.
func (m *Manager) DeleteSite(domain string, removeFiles bool) error {
	if err := ValidateDomain(domain); err != nil {
		return err
	}
	site, _ := m.store.GetSiteByDomain(domain)

	_ = os.Remove(filepath.Join(m.cfg.TengineSitesEn, domain+".conf"))
	_ = os.Remove(filepath.Join(m.cfg.TengineSitesDir, domain+".conf"))

	if removeFiles && site != nil && site.RootPath != "" {
		base := filepath.Dir(site.RootPath)
		if strings.HasPrefix(base, filepath.Clean(m.cfg.WebRootBase)) && base != filepath.Clean(m.cfg.WebRootBase) {
			_ = os.RemoveAll(base)
		}
	}

	_ = m.Reload()
	return m.store.DeleteSite(domain)
}

// RenderVHost builds the Tengine virtual host configuration block.
func (m *Manager) RenderVHost(site *store.Site) string {
	serverNames := site.Domain
	if strings.TrimSpace(site.Aliases) != "" {
		serverNames += " " + strings.TrimSpace(site.Aliases)
	}

	accessLog := filepath.Join(m.cfg.TengineLogDir, site.Domain+".access.log")
	errorLog := filepath.Join(m.cfg.TengineLogDir, site.Domain+".error.log")

	locationBlock := m.renderLocationBlock(site)

	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Managed by tengine-panel (%s)\n", site.Domain))

	if site.SSLEnabled && site.ForceHTTPS {
		b.WriteString(fmt.Sprintf(`server {
    listen 80;
    listen [::]:80;
    server_name %s;
    return 301 https://$host$request_uri;
}

`, serverNames))
	} else {
		b.WriteString(fmt.Sprintf(`server {
    listen 80;
    listen [::]:80;
    server_name %s;
    root %s;
    index index.php index.html index.htm;

    access_log %s;
    error_log %s;

%s
}
`, serverNames, site.RootPath, accessLog, errorLog, locationBlock))
	}

	if site.SSLEnabled {
		certPath := fmt.Sprintf("/etc/letsencrypt/live/%s/fullchain.pem", site.Domain)
		keyPath := fmt.Sprintf("/etc/letsencrypt/live/%s/privkey.pem", site.Domain)
		b.WriteString(fmt.Sprintf(`
server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name %s;
    root %s;
    index index.php index.html index.htm;

    ssl_certificate %s;
    ssl_certificate_key %s;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers HIGH:!aNULL:!MD5;
    ssl_prefer_server_ciphers on;

    access_log %s;
    error_log %s;

%s
}
`, serverNames, site.RootPath, certPath, keyPath, accessLog, errorLog, locationBlock))
	}

	return b.String()
}

func (m *Manager) renderLocationBlock(site *store.Site) string {
	var b strings.Builder

	if site.SiteType == "proxy" && site.ProxyPass != "" {
		b.WriteString(fmt.Sprintf(`    location / {
        proxy_pass %s;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
`, site.ProxyPass))
		return b.String()
	}

	switch site.RewriteMode {
	case "spa":
		b.WriteString(`    location / {
        try_files $uri $uri/ /index.html;
    }
`)
	case "laravel", "wordpress":
		b.WriteString(`    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }
`)
	default:
		b.WriteString(`    location / {
        try_files $uri $uri/ =404;
    }
`)
	}

	if site.SiteType == "php" && site.PHPVersion != "" {
		sock := fmt.Sprintf("/run/php/php%s-fpm.sock", site.PHPVersion)
		b.WriteString(fmt.Sprintf(`
    location ~ \.php$ {
        include snippets/fastcgi-php.conf;
        fastcgi_pass unix:%s;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
    }
`, sock))
	}

	if strings.TrimSpace(site.CustomRules) != "" {
		b.WriteString("\n    # Custom rules\n")
		for _, line := range strings.Split(site.CustomRules, "\n") {
			b.WriteString("    " + line + "\n")
		}
	}

	b.WriteString(`
    location ~ /\.(?!well-known).* {
        deny all;
    }`)
	return b.String()
}

func (m *Manager) createDefaultIndex(site *store.Site) {
	idxHTML := filepath.Join(site.RootPath, "index.html")
	idxPHP := filepath.Join(site.RootPath, "index.php")
	if _, err := os.Stat(idxHTML); err == nil {
		return
	}
	if _, err := os.Stat(idxPHP); err == nil {
		return
	}
	content := fmt.Sprintf("<!DOCTYPE html><html><head><title>%s</title></head><body><h1>%s is live on Tengine!</h1></body></html>\n", site.Domain, site.Domain)
	_ = os.WriteFile(idxHTML, []byte(content), 0o644)
}

func readFileIfExists(path string) ([]byte, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	return b, true
}
