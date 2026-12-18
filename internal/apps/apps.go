package apps

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

type AppInfo struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Category      string `json:"category"` // webserver, database, php, ssl
	Description   string `json:"description"`
	Installed     bool   `json:"installed"`
	Version       string `json:"version"`
	LatestVersion string `json:"latest_version"`
	HasUpdate     bool   `json:"has_update"`
}

type JobStatus struct {
	Running bool   `json:"running"`
	AppID   string `json:"app_id"`
	Action  string `json:"action"`
	Success bool   `json:"success"`
	Error   string `json:"error"`
	Output  string `json:"output"`
}

type Manager struct {
	mu     sync.Mutex
	status JobStatus
	buf    bytes.Buffer
}

func NewManager() *Manager {
	return &Manager{}
}

func (m *Manager) GetJobStatus() JobStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.status
	st.Output = m.buf.String()
	return st
}

// ListApps detects installation status of supported server stack packages.
func (m *Manager) ListApps() []AppInfo {
	return []AppInfo{
		detectBin("tengine", "Tengine Web Server", "webserver", "Fork Nginx dari Alibaba (versi terbaru 3.2.1 + systemd)", "tengine", "-v"),
		detectBin("mariadb", "MariaDB Server", "database", "Database SQL kompatibel MySQL (port 3306)", "mariadbd", "--version"),
		detectBin("postgresql", "PostgreSQL", "database", "Database relasional tingkat lanjut (port 5432)", "psql", "--version"),
		detectAdminer(),
		detectBin("certbot", "Certbot (Let's Encrypt)", "ssl", "ACME client untuk menerbitkan dan memperbarui sertifikat SSL gratis", "certbot", "--version"),
		detectPHP("8.1"),
		detectPHP("8.2"),
		detectPHP("8.3"),
		detectPHP("8.4"),
		detectPHP("8.5"),
		detectPHP("8.6"),
	}
}

func detectBin(id, name, cat, desc, bin, verFlag string) AppInfo {
	info := AppInfo{ID: id, Name: name, Category: cat, Description: desc}
	if _, err := exec.LookPath(bin); err == nil {
		info.Installed = true
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, bin, verFlag).CombinedOutput()
		line := strings.Split(strings.TrimSpace(string(out)), "\n")[0]
		info.Version = line
	}
	return info
}

func IsAdminerInstalled() bool {
	_, err := os.Stat("/var/www/_adminer/index.php")
	return err == nil
}

func detectAdminer() AppInfo {
	info := AppInfo{
		ID:          "adminer",
		Name:        "Adminer (Web DB Manager)",
		Category:    "database",
		Description: "Antarmuka web ringan untuk mengelola PostgreSQL & MariaDB (auto-login per situs)",
	}
	if IsAdminerInstalled() {
		info.Installed = true
		info.Version = readAdminerVersion()
	}
	return info
}

func readAdminerVersion() string {
	if b, err := os.ReadFile("/var/www/_adminer/version.txt"); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			return v
		}
	}
	if b, err := os.ReadFile("/var/www/_adminer/index.php"); err == nil {
		re := regexp.MustCompile(`(?i)VERSION\s*=\s*['"]([0-9]+\.[0-9]+\.[0-9]+)['"]`)
		if m := re.FindSubmatch(b); len(m) > 1 {
			return string(m[1])
		}
	}
	return "latest (PHP)"
}

func detectPHP(ver string) AppInfo {
	id := "php" + ver
	info := AppInfo{
		ID:          id,
		Name:        "PHP " + ver + " FPM",
		Category:    "php",
		Description: "PHP-FPM + ekstensi umum (mysql, pgsql, curl, mbstring, xml, zip)",
	}
	bin := "php" + ver
	if _, err := exec.LookPath(bin); err == nil {
		info.Installed = true
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, bin, "-v").CombinedOutput()
		info.Version = strings.Split(strings.TrimSpace(string(out)), "\n")[0]
	}
	return info
}

// CheckUpdates inspects available updates for installed server apps.
func (m *Manager) CheckUpdates() []AppInfo {
	list := m.ListApps()
	_, _ = exec.Command("apt-get", "update", "-qq").CombinedOutput()

	tengineLatest := fetchGitHubLatestTag("alibaba/tengine")
	adminerLatest := fetchGitHubLatestTag("vrana/adminer")

	verNumRe := regexp.MustCompile(`[0-9]+\.[0-9]+(\.[0-9]+)?`)
	for i := range list {
		if !list[i].Installed {
			continue
		}
		switch list[i].ID {
		case "tengine":
			if tengineLatest != "" {
				list[i].LatestVersion = tengineLatest
				cur := verNumRe.FindString(list[i].Version)
				if cur != "" && cur != strings.TrimPrefix(tengineLatest, "v") {
					list[i].HasUpdate = true
				}
			}
		case "adminer":
			if adminerLatest != "" {
				latest := strings.TrimPrefix(adminerLatest, "v")
				list[i].LatestVersion = latest
				cur := verNumRe.FindString(list[i].Version)
				if cur == "" || cur != latest {
					list[i].HasUpdate = true
				}
			}
		case "mariadb":
			list[i].LatestVersion, list[i].HasUpdate = checkAptUpdate("mariadb-server")
		case "postgresql":
			list[i].LatestVersion, list[i].HasUpdate = checkAptUpdate(detectPostgresMajorPkg())
		case "certbot":
			list[i].LatestVersion, list[i].HasUpdate = checkAptUpdate("certbot")
		case "php8.1", "php8.2", "php8.3", "php8.4", "php8.5", "php8.6":
			list[i].LatestVersion, list[i].HasUpdate = checkAptUpdate(list[i].ID + "-fpm")
		}
	}
	return list
}

func fetchGitHubLatestTag(repo string) string {
	client := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get("https://github.com/" + repo + "/releases/latest")
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	loc := resp.Header.Get("Location")
	if parts := strings.Split(loc, "/releases/tag/"); len(parts) > 1 {
		return strings.TrimSpace(parts[len(parts)-1])
	}
	return ""
}

func detectPostgresMajorPkg() string {
	entries, err := os.ReadDir("/etc/postgresql")
	if err == nil {
		var latest string
		for _, e := range entries {
			if e.IsDir() {
				latest = "postgresql-" + e.Name()
			}
		}
		if latest != "" {
			return latest
		}
	}
	return "postgresql"
}

func checkAptUpdate(pkg string) (candidate string, hasUpdate bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "apt-cache", "policy", pkg).CombinedOutput()
	if err != nil {
		return "", false
	}
	var installed string
	for _, line := range strings.Split(string(out), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "Installed:") {
			installed = strings.TrimSpace(strings.TrimPrefix(trim, "Installed:"))
		} else if strings.HasPrefix(trim, "Candidate:") {
			candidate = strings.TrimSpace(strings.TrimPrefix(trim, "Candidate:"))
		}
	}
	if installed != "" && candidate != "" && installed != "(none)" && candidate != "(none)" && installed != candidate {
		return candidate, true
	}
	return candidate, false
}

// StartAction runs install, update, or remove asynchronously for an allowlisted app ID.
func (m *Manager) StartAction(appID, action string) error {
	script, err := buildScript(appID, action)
	if err != nil {
		return err
	}

	m.mu.Lock()
	if m.status.Running {
		m.mu.Unlock()
		return errors.New("proses instalasi/hapus lain sedang berjalan, tunggu hingga selesai")
	}
	m.buf.Reset()
	m.status = JobStatus{
		Running: true,
		AppID:   appID,
		Action:  action,
	}
	m.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()

		cmd := exec.CommandContext(ctx, "bash", "-c", script)
		cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
		w := &syncBuffer{m: m}
		cmd.Stdout = w
		cmd.Stderr = w

		runErr := cmd.Run()
		m.mu.Lock()
		m.status.Running = false
		if runErr != nil {
			m.status.Success = false
			m.status.Error = runErr.Error()
		} else {
			m.status.Success = true
			m.status.Error = ""
		}
		m.mu.Unlock()
	}()

	return nil
}

type syncBuffer struct {
	m *Manager
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.m.mu.Lock()
	defer s.m.mu.Unlock()
	return s.m.buf.Write(p)
}

func buildScript(appID, action string) (string, error) {
	if action != "install" && action != "update" && action != "remove" {
		return "", errors.New("aksi tidak valid")
	}

	if action == "update" {
		switch appID {
		case "tengine":
			return tengineInstallScript, nil
		case "adminer":
			return adminerInstallScript, nil
		case "mariadb":
			return "apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install --only-upgrade -y mariadb-server && systemctl restart mariadb", nil
		case "postgresql":
			pgPkg := detectPostgresMajorPkg()
			return fmt.Sprintf("apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install --only-upgrade -y %s %s && systemctl restart postgresql", pgPkg, strings.Replace(pgPkg, "postgresql-", "postgresql-client-", 1)), nil
		case "certbot":
			return "apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install --only-upgrade -y certbot", nil
		case "php8.1", "php8.2", "php8.3", "php8.4", "php8.5", "php8.6":
			return fmt.Sprintf("apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install --only-upgrade -y '%[1]s*' && systemctl restart %[1]s-fpm", appID), nil
		default:
			return "", errors.New("aplikasi tidak dikenal")
		}
	}

	if action == "remove" {
		switch appID {
		case "tengine":
			return "systemctl disable --now tengine || true; rm -f /usr/sbin/tengine /usr/local/bin/tengine /etc/systemd/system/tengine.service; systemctl daemon-reload", nil
		case "mariadb":
			return "apt-get remove -y mariadb-server && apt-get autoremove -y", nil
		case "postgresql":
			return "apt-get remove -y postgresql postgresql-contrib && apt-get autoremove -y", nil
		case "certbot":
			return "apt-get remove -y certbot && apt-get autoremove -y", nil
		case "adminer":
			return "rm -rf /var/www/_adminer /etc/tengine/sites-enabled/_adminer.conf /etc/tengine/sites-available/_adminer.conf && systemctl reload tengine || true", nil
		case "php8.1", "php8.2", "php8.3", "php8.4", "php8.5", "php8.6":
			ver := strings.TrimPrefix(appID, "php")
			return fmt.Sprintf("systemctl disable --now %[1]s-fpm || true; DEBIAN_FRONTEND=noninteractive apt-get purge -y '%[1]s*' && rm -rf /etc/php/%[2]s && apt-get autoremove -y", appID, ver), nil
		default:
			return "", errors.New("aplikasi tidak dikenal")
		}
	}

	// Install scripts
	switch appID {
	case "tengine":
		return tengineInstallScript, nil
	case "mariadb":
		return "apt-get update && apt-get install -y mariadb-server && systemctl enable --now mariadb", nil
	case "postgresql":
		return "apt-get update && apt-get install -y postgresql postgresql-contrib && systemctl enable --now postgresql", nil
	case "certbot":
		return "apt-get update && apt-get install -y certbot", nil
	case "adminer":
		return adminerInstallScript, nil
	case "php8.1", "php8.2", "php8.3", "php8.4", "php8.5", "php8.6":
		return phpInstallScript(appID), nil
	default:
		return "", errors.New("aplikasi tidak dikenal")
	}
}

func phpInstallScript(phpID string) string {
	return fmt.Sprintf(`set -e
apt-get update
apt-get install -y lsb-release ca-certificates apt-transport-https curl gnupg2
. /etc/os-release
if [ "$ID" = "debian" ]; then
  if [ ! -f /etc/apt/sources.list.d/sury-php.list ]; then
    curl -fsSL https://packages.sury.org/php/apt.gpg -o /etc/apt/trusted.gpg.d/php.gpg
    echo "deb https://packages.sury.org/php/ $(lsb_release -sc) main" > /etc/apt/sources.list.d/sury-php.list
    apt-get update
  fi
elif [ "$ID" = "ubuntu" ]; then
  apt-get install -y software-properties-common
  add-apt-repository -y ppa:ondrej/php || true
  apt-get update
fi
apt-get install -y %[1]s-fpm %[1]s-cli %[1]s-common %[1]s-mysql %[1]s-pgsql %[1]s-curl %[1]s-mbstring %[1]s-xml %[1]s-zip
systemctl enable --now %[1]s-fpm
`, phpID)
}

const tengineInstallScript = `set -e
apt-get update
apt-get install -y curl tar ca-certificates lsb-release

TENGINE_VER="3.2.1"
ARCH="$(dpkg --print-architecture)"
CODENAME="$(lsb_release -sc)"
DEB_URL="$(curl -fsSL "https://api.github.com/repos/alibaba/tengine/releases/tags/${TENGINE_VER}" \
  | grep -oE "https://github.com/alibaba/tengine/releases/download/${TENGINE_VER}/tengine_${TENGINE_VER}[^\"]*\.${CODENAME}_${ARCH}\.deb" \
  | head -n1 || true)"

if [ -n "$DEB_URL" ]; then
  curl -fsSL "$DEB_URL" -o /tmp/tengine.deb
  apt-get install -y /tmp/tengine.deb
  rm -f /tmp/tengine.deb
else
  apt-get install -y build-essential libpcre2-dev zlib1g-dev libssl-dev
  cd /tmp
  rm -rf "tengine-${TENGINE_VER}" "tengine-${TENGINE_VER}.tar.gz"
  curl -fsSL "https://github.com/alibaba/tengine/archive/refs/tags/${TENGINE_VER}.tar.gz" -o "tengine-${TENGINE_VER}.tar.gz"
  tar -xzf "tengine-${TENGINE_VER}.tar.gz"
  cd "tengine-${TENGINE_VER}"

  ./configure \
    --prefix=/etc/tengine \
    --sbin-path=/usr/sbin/tengine \
    --conf-path=/etc/tengine/nginx.conf \
    --error-log-path=/var/log/tengine/error.log \
    --http-log-path=/var/log/tengine/access.log \
    --pid-path=/run/tengine.pid \
    --lock-path=/run/tengine.lock \
    --user=www-data \
    --group=www-data \
    --with-http_ssl_module \
    --with-http_v2_module \
    --with-http_realip_module \
    --with-http_gzip_static_module \
    --with-http_stub_status_module

  make -j"$(nproc)"
  make install
  cd /tmp
  rm -rf "tengine-${TENGINE_VER}" "tengine-${TENGINE_VER}.tar.gz"
fi

mkdir -p /etc/tengine/sites-available /etc/tengine/sites-enabled /etc/tengine/snippets /var/log/tengine /var/www

if [ -x /usr/sbin/tengine ]; then
  ln -sf /usr/sbin/tengine /usr/local/bin/tengine
elif [ -x /usr/sbin/nginx ]; then
  ln -sf /usr/sbin/nginx /usr/local/bin/tengine
fi

if [ ! -f /etc/tengine/snippets/fastcgi-php.conf ]; then
  cat <<'EOF' > /etc/tengine/snippets/fastcgi-php.conf
fastcgi_split_path_info ^(.+?\.php)(/.*)$;
try_files $fastcgi_script_name =404;
set $path_info $fastcgi_path_info;
fastcgi_param PATH_INFO $path_info;
fastcgi_index index.php;
include fastcgi_params;
EOF
fi

if [ -f /etc/tengine/tengine.conf ]; then
  grep -q "^user " /etc/tengine/tengine.conf && sed -i 's/^user .*/user www-data;/' /etc/tengine/tengine.conf || sed -i '1i user www-data;' /etc/tengine/tengine.conf
  grep -q "sites-enabled" /etc/tengine/tengine.conf || sed -i '/http {/a \    include /etc/tengine/sites-enabled/*.conf;' /etc/tengine/tengine.conf
fi
if [ -f /etc/tengine/nginx.conf ] && ! grep -q "sites-enabled" /etc/tengine/nginx.conf; then
  sed -i '/http {/a \    include /etc/tengine/sites-enabled/*.conf;' /etc/tengine/nginx.conf
fi

if [ -d /etc/nginx/conf.d ]; then
  echo "include /etc/tengine/sites-enabled/*.conf;" > /etc/nginx/conf.d/tengine-panel-sites.conf
  mkdir -p /etc/nginx/snippets
  ln -sf /etc/tengine/snippets/fastcgi-php.conf /etc/nginx/snippets/fastcgi-php.conf
fi

if [ ! -f /etc/systemd/system/tengine.service ] && [ ! -f /lib/systemd/system/tengine.service ] && [ ! -f /usr/lib/systemd/system/tengine.service ]; then
  cat <<'EOF' > /etc/systemd/system/tengine.service
[Unit]
Description=Tengine Web Server
After=network-online.target remote-fs.target nss-lookup.target
Wants=network-online.target

[Service]
Type=forking
PIDFile=/run/tengine.pid
ExecStartPre=/usr/sbin/tengine -t
ExecStart=/usr/sbin/tengine
ExecReload=/bin/kill -s HUP $MAINPID
ExecStop=/bin/kill -s QUIT $MAINPID
PrivateTmp=true

[Install]
WantedBy=multi-user.target
EOF
fi

systemctl daemon-reload
systemctl enable tengine
systemctl restart tengine
`

const adminerInstallScript = `set -e
mkdir -p /var/www/_adminer
curl -fsSL "https://www.adminer.org/latest.php" -o /var/www/_adminer/index.php
curl -fsSL "https://raw.githubusercontent.com/oubrecht-com/Adminer-phpMyAdmin-Style/main/adminer/adminer.css" -o /var/www/_adminer/adminer.css || true
VER="$(grep -oE "VERSION\s*=\s*['\"][0-9]+\.[0-9]+\.[0-9]+['\"]" /var/www/_adminer/index.php | head -n1 | grep -oE "[0-9]+\.[0-9]+\.[0-9]+" || true)"
if [ -n "$VER" ]; then
  echo "$VER" > /var/www/_adminer/version.txt
fi
chown -R www-data:www-data /var/www/_adminer

PHP_SOCK="$(ls /run/php/php*-fpm.sock 2>/dev/null | sort -V | tail -n1 || true)"
if [ -z "$PHP_SOCK" ]; then
  echo "PHP-FPM socket tidak ditemukan. Pasang PHP terlebih dahulu." >&2
  exit 1
fi

mkdir -p /etc/tengine/sites-available /etc/tengine/sites-enabled
cat <<EOF > /etc/tengine/sites-available/_adminer.conf
server {
    listen 127.0.0.1:8444;
    server_name localhost;
    root /var/www/_adminer;
    index index.php;

    location /_adminer/ {
        alias /var/www/_adminer/;
        index index.php;
        try_files \$uri \$uri/ /_adminer/index.php?\$args;
    }

    location ~ ^/_adminer/(.+\.php)$ {
        alias /var/www/_adminer/\$1;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /var/www/_adminer/\$1;
        fastcgi_pass unix:${PHP_SOCK};
    }

    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
        fastcgi_pass unix:${PHP_SOCK};
    }
}
EOF

ln -sf /etc/tengine/sites-available/_adminer.conf /etc/tengine/sites-enabled/_adminer.conf
tengine -t
systemctl reload tengine
`
