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
	if site.FastCGICache {
		if err := m.EnsureFastCGICacheZone(); err != nil {
			return fmt.Errorf("gagal menyiapkan zona FastCGI Cache: %w", err)
		}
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
	maxBodySize := m.GetClientMaxBodySize()

	var b strings.Builder
	b.WriteString(fmt.Sprintf("# Managed by tengine-panel (%s)\n", site.Domain))

	if site.SSLEnabled && site.ForceHTTPS {
		b.WriteString(fmt.Sprintf(`server {
    listen 80;
    listen [::]:80;
    server_name %s;

    location ^~ /.well-known/acme-challenge/ {
        root %s;
        default_type "text/plain";
    }

    location / {
        return 301 https://$host$request_uri;
    }
}

`, serverNames, site.RootPath))
	} else {
		b.WriteString(fmt.Sprintf(`server {
    listen 80;
    listen [::]:80;
    server_name %s;
    root %s;
    index index.php index.html index.htm;
    client_max_body_size %s;

    access_log %s;
    error_log %s;

%s
}
`, serverNames, site.RootPath, maxBodySize, accessLog, errorLog, locationBlock))
	}

	if site.SSLEnabled {
		certPath := fmt.Sprintf("/etc/letsencrypt/live/%s/fullchain.pem", site.Domain)
		keyPath := fmt.Sprintf("/etc/letsencrypt/live/%s/privkey.pem", site.Domain)
		b.WriteString(fmt.Sprintf(`
server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name %s;
    root %s;
    index index.php index.html index.htm;
    client_max_body_size %s;

    ssl_certificate %s;
    ssl_certificate_key %s;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers HIGH:!aNULL:!MD5;
    ssl_prefer_server_ciphers on;

    access_log %s;
    error_log %s;

%s
}
`, serverNames, site.RootPath, maxBodySize, certPath, keyPath, accessLog, errorLog, locationBlock))
	}

	return b.String()
}

func (m *Manager) renderLocationBlock(site *store.Site) string {
	var b strings.Builder

	if site.SiteType == "proxy" && site.ProxyPass != "" {
		b.WriteString(fmt.Sprintf(`    location ^~ /.well-known/acme-challenge/ {
        root %s;
        default_type "text/plain";
    }

    location / {
        proxy_pass %s;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
`, site.RootPath, site.ProxyPass))
		if strings.TrimSpace(site.CustomRules) != "" {
			b.WriteString("\n    # Custom rules\n")
			for _, line := range strings.Split(site.CustomRules, "\n") {
				b.WriteString("    " + line + "\n")
			}
		}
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
	case "php_clean":
		b.WriteString(`    location / {
        try_files $uri $uri/ @php_clean;
    }
    location @php_clean {
        rewrite ^/(.+?)/?$ /$1.php last;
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
		cacheDirectives := ""
		if site.FastCGICache {
			cacheDirectives = `
        set $skip_cache 0;
        if ($request_method = POST) { set $skip_cache 1; }
        if ($query_string != "") { set $skip_cache 1; }
        if ($request_uri ~* "/(wp-admin|admin|login|logout|api)/") { set $skip_cache 1; }
        if ($http_cookie ~* "wordpress_logged_in_|wp-postpass_|PHPSESSID|laravel_session") { set $skip_cache 1; }
        fastcgi_cache TENGINE_PHP_CACHE;
        fastcgi_cache_valid 200 301 302 60m;
        fastcgi_cache_bypass $skip_cache;
        fastcgi_no_cache $skip_cache;
        add_header X-FastCGI-Cache $upstream_cache_status;
        add_header X-Cache-Status $upstream_cache_status;`
		}
		b.WriteString(fmt.Sprintf(`
    location ~ \.php$ {
        include snippets/fastcgi-php.conf;
        fastcgi_pass unix:%s;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;%s
    }
`, sock, cacheDirectives))
	}

	if validExpires[site.ExpiresHeader] {
		b.WriteString(fmt.Sprintf(`
    location ~* \.(jpg|jpeg|png|gif|ico|webp|svg|css|js|woff|woff2|ttf|eot)$ {
        expires %s;
        add_header Cache-Control "public, no-transform";
        access_log off;
    }
`, site.ExpiresHeader))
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

// ConfigurePanelDomain sets up a Tengine reverse proxy for the panel itself so it can be accessed
// via a domain name without a port (port 80/443), optionally issuing a Let's Encrypt SSL certificate.
func (m *Manager) ConfigurePanelDomain(domain, email, listenAddr string, enableSSL bool) error {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if domain == "" {
		_ = os.Remove(filepath.Join(m.cfg.TengineSitesEn, "_panel.conf"))
		_ = os.Remove(filepath.Join(m.cfg.TengineSitesDir, "_panel.conf"))
		_ = m.Reload()
		return nil
	}
	if err := ValidateDomain(domain); err != nil {
		return err
	}

	port := "8443"
	if idx := strings.LastIndex(listenAddr, ":"); idx != -1 && idx+1 < len(listenAddr) {
		port = listenAddr[idx+1:]
	}
	upstream := "http://127.0.0.1:" + port

	acmeRoot := filepath.Join(m.cfg.WebRootBase, "_panel_acme")
	_ = os.MkdirAll(filepath.Join(acmeRoot, ".well-known", "acme-challenge"), 0o755)
	_ = os.MkdirAll(m.cfg.TengineSitesDir, 0o755)
	_ = os.MkdirAll(m.cfg.TengineSitesEn, 0o755)

	confPath := filepath.Join(m.cfg.TengineSitesDir, "_panel.conf")
	enPath := filepath.Join(m.cfg.TengineSitesEn, "_panel.conf")

	httpConf := fmt.Sprintf(`# Managed by tengine-panel (Panel Domain)
server {
    listen 80;
    listen [::]:80;
    server_name %s;
    client_max_body_size 1024M;

    location /.well-known/acme-challenge/ {
        root %s;
    }

    location / {
        proxy_pass %s;
        proxy_http_version 1.1;
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
`, domain, acmeRoot, upstream)

	if err := os.WriteFile(confPath, []byte(httpConf), 0o644); err != nil {
		return err
	}
	_ = os.Remove(enPath)
	if err := os.Symlink(confPath, enPath); err != nil {
		_ = os.WriteFile(enPath, []byte(httpConf), 0o644)
	}

	if out, err := m.TestConfig(); err != nil {
		_ = os.Remove(enPath)
		_ = os.Remove(confPath)
		return fmt.Errorf("konfigurasi Tengine gagal: %v (%s)", err, out)
	}
	if err := system.ControlService(m.resolveServiceName(), "reload"); err != nil {
		return err
	}

	if !enableSSL {
		return nil
	}

	if _, err := exec.LookPath(m.cfg.CertbotBin); err != nil {
		return errors.New("certbot belum terpasang; pasang terlebih dahulu di menu Aplikasi")
	}

	args := []string{
		"certonly", "--webroot", "-w", acmeRoot, "-d", domain,
		"--non-interactive", "--agree-tos",
	}
	if strings.TrimSpace(email) != "" {
		args = append(args, "-m", strings.TrimSpace(email))
	} else {
		args = append(args, "--register-unsafely-without-email")
	}
	if out, err := system.RunCommand(90*time.Second, m.cfg.CertbotBin, args...); err != nil {
		return fmt.Errorf("certbot gagal menerbitkan SSL panel: %v (%s)", err, out)
	}

	httpsConf := fmt.Sprintf(`# Managed by tengine-panel (Panel Domain HTTPS)
server {
    listen 80;
    listen [::]:80;
    server_name %s;

    location /.well-known/acme-challenge/ {
        root %s;
    }

    location / {
        return 301 https://$host$request_uri;
    }
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name %s;
    client_max_body_size 1024M;

    ssl_certificate /etc/letsencrypt/live/%s/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/%s/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    ssl_ciphers HIGH:!aNULL:!MD5;
    ssl_prefer_server_ciphers on;

    location / {
        proxy_pass %s;
        proxy_http_version 1.1;
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
`, domain, acmeRoot, domain, domain, domain, upstream)

	if err := os.WriteFile(confPath, []byte(httpsConf), 0o644); err != nil {
		return err
	}
	if out, err := m.TestConfig(); err != nil {
		_ = os.WriteFile(confPath, []byte(httpConf), 0o644)
		return fmt.Errorf("konfigurasi HTTPS panel tidak valid: %v (%s)", err, out)
	}
	return system.ControlService(m.resolveServiceName(), "reload")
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

const fastCGICacheDir = "/var/cache/tengine/fastcgi"

// EnsureFastCGICacheZone creates the cache directory and ensures fastcgi_cache_path is included in Tengine's http block.
func (m *Manager) EnsureFastCGICacheZone() error {
	if err := os.MkdirAll(fastCGICacheDir, 0o755); err != nil {
		return err
	}
	_, _ = system.RunCommand(5*time.Second, "chown", "-R", "www-data:www-data", "/var/cache/tengine")

	snippetPath := "/etc/tengine/snippets/fastcgi_cache_zone.conf"
	_ = os.MkdirAll(filepath.Dir(snippetPath), 0o755)
	zoneConf := fmt.Sprintf("fastcgi_cache_path %s levels=1:2 keys_zone=TENGINE_PHP_CACHE:100m inactive=60m use_temp_path=off;\nfastcgi_cache_key \"$scheme$request_method$host$request_uri\";\n", fastCGICacheDir)
	if err := os.WriteFile(snippetPath, []byte(zoneConf), 0o644); err != nil {
		return err
	}

	for _, mainConf := range []string{"/etc/tengine/tengine.conf", "/etc/tengine/nginx.conf"} {
		data, err := os.ReadFile(mainConf)
		if err != nil {
			continue
		}
		text := string(data)
		if strings.Contains(text, "fastcgi_cache_zone.conf") || strings.Contains(text, "TENGINE_PHP_CACHE") {
			continue
		}
		updated := strings.Replace(text, "http {", "http {\n    include /etc/tengine/snippets/fastcgi_cache_zone.conf;", 1)
		if updated != text {
			_ = os.WriteFile(mainConf, []byte(updated), 0o644)
		}
	}
	return nil
}

// PurgeFastCGICache clears all cached FastCGI files from disk.
func (m *Manager) PurgeFastCGICache() error {
	entries, err := os.ReadDir(fastCGICacheDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(fastCGICacheDir, e.Name()))
	}
	return nil
}

var (
	validExpires             = map[string]bool{"7d": true, "30d": true, "90d": true, "365d": true}
	workerValueRe            = regexp.MustCompile(`^(auto|[1-9][0-9]?)$`)
	workerLineRe             = regexp.MustCompile(`(?m)^worker_processes\s+[^;]+;`)
	clientMaxBodySizeValueRe = regexp.MustCompile(`^(0|[1-9][0-9]*[kKmMgG]?)$`)
	clientMaxBodySizeLineRe  = regexp.MustCompile(`(?m)^(\s*)client_max_body_size\s+[^;]+;`)
)

// GetWorkerProcesses reads the current worker_processes directive from Tengine's main config.
func (m *Manager) GetWorkerProcesses() string {
	for _, mainConf := range []string{"/etc/tengine/tengine.conf", "/etc/tengine/nginx.conf"} {
		data, err := os.ReadFile(mainConf)
		if err != nil {
			continue
		}
		if match := workerLineRe.FindString(string(data)); match != "" {
			fields := strings.Fields(strings.TrimSuffix(match, ";"))
			if len(fields) == 2 {
				return fields[1]
			}
		}
	}
	return "auto"
}

// SetWorkerProcesses updates the global worker_processes directive in Tengine's main config.
func (m *Manager) SetWorkerProcesses(val string) error {
	val = strings.TrimSpace(strings.ToLower(val))
	if val == "" {
		return nil
	}
	if !workerValueRe.MatchString(val) {
		return fmt.Errorf("jumlah worker tidak valid (gunakan 'auto' atau angka 1-99): %q", val)
	}
	newLine := fmt.Sprintf("worker_processes %s;", val)
	for _, mainConf := range []string{"/etc/tengine/tengine.conf", "/etc/tengine/nginx.conf"} {
		data, err := os.ReadFile(mainConf)
		if err != nil {
			continue
		}
		text := string(data)
		var updated string
		if workerLineRe.MatchString(text) {
			updated = workerLineRe.ReplaceAllString(text, newLine)
		} else {
			updated = newLine + "\n" + text
		}
		if err := os.WriteFile(mainConf, []byte(updated), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// ValidateClientMaxBodySize validates and normalizes a client_max_body_size value (e.g. 128M, 1G, 0).
func ValidateClientMaxBodySize(val string) (string, error) {
	val = strings.TrimSpace(val)
	if val == "" {
		return "", errors.New("nilai client_max_body_size tidak boleh kosong")
	}
	if !clientMaxBodySizeValueRe.MatchString(val) {
		return "", fmt.Errorf("format client_max_body_size tidak valid (contoh: 128M, 512M, 1G, 10G, atau 0): %q", val)
	}
	return strings.ToUpper(val), nil
}

// GetClientMaxBodySize returns the configured global client_max_body_size (default 128M).
func (m *Manager) GetClientMaxBodySize() string {
	if m.store != nil {
		if val, err := m.store.GetSetting("client_max_body_size"); err == nil && strings.TrimSpace(val) != "" {
			if norm, err := ValidateClientMaxBodySize(val); err == nil {
				return norm
			}
		}
	}
	for _, mainConf := range []string{"/etc/tengine/tengine.conf", "/etc/tengine/nginx.conf"} {
		data, err := os.ReadFile(mainConf)
		if err != nil {
			continue
		}
		if match := clientMaxBodySizeLineRe.FindString(string(data)); match != "" {
			fields := strings.Fields(strings.TrimSuffix(strings.TrimSpace(match), ";"))
			if len(fields) == 2 {
				if norm, err := ValidateClientMaxBodySize(fields[1]); err == nil {
					return norm
				}
			}
		}
	}
	return "128M"
}

// SetClientMaxBodySize updates global client_max_body_size in main config, store, and managed vhosts, then reloads Tengine.
func (m *Manager) SetClientMaxBodySize(val string) error {
	norm, err := ValidateClientMaxBodySize(val)
	if err != nil {
		return err
	}

	type fileBackup struct {
		path    string
		content []byte
	}
	var backups []fileBackup
	restoreFiles := func() {
		for _, b := range backups {
			_ = os.WriteFile(b.path, b.content, 0o644)
		}
	}

	for _, mainConf := range []string{"/etc/tengine/tengine.conf", "/etc/tengine/nginx.conf"} {
		data, err := os.ReadFile(mainConf)
		if err != nil {
			continue
		}
		backups = append(backups, fileBackup{path: mainConf, content: data})
		text := string(data)
		var updated string
		if clientMaxBodySizeLineRe.MatchString(text) {
			updated = clientMaxBodySizeLineRe.ReplaceAllString(text, fmt.Sprintf("${1}client_max_body_size %s;", norm))
		} else if strings.Contains(text, "http {") {
			updated = strings.Replace(text, "http {", fmt.Sprintf("http {\n    client_max_body_size %s;", norm), 1)
		} else {
			updated = text
		}
		if err := os.WriteFile(mainConf, []byte(updated), 0o644); err != nil {
			restoreFiles()
			return err
		}
	}

	var prevSetting string
	if m.store != nil {
		prevSetting, _ = m.store.GetSetting("client_max_body_size")
		if err := m.store.SetSetting("client_max_body_size", norm); err != nil {
			restoreFiles()
			return err
		}

		sites, err := m.store.ListSites()
		if err == nil {
			for i := range sites {
				confPath := filepath.Join(m.cfg.TengineSitesDir, sites[i].Domain+".conf")
				prevConf, hadPrev := readFileIfExists(confPath)
				if !hadPrev {
					continue
				}
				backups = append(backups, fileBackup{path: confPath, content: prevConf})
				vhost := m.RenderVHost(&sites[i])
				if err := os.WriteFile(confPath, []byte(vhost), 0o644); err != nil {
					restoreFiles()
					_ = m.store.SetSetting("client_max_body_size", prevSetting)
					return err
				}
			}
		}
	}

	if err := m.Reload(); err != nil {
		restoreFiles()
		if m.store != nil {
			_ = m.store.SetSetting("client_max_body_size", prevSetting)
		}
		return err
	}
	return nil
}
