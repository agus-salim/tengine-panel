package php

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/agus-salim/tengine-panel/internal/system"
)

var (
	phpVersionRe = regexp.MustCompile(`^8\.[0-9]$`)
	safeExtRe    = regexp.MustCompile(`^[a-z0-9-]{2,32}$`)
)

type ExtInfo struct {
	Name        string `json:"name"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Installed   bool   `json:"installed"`
}

// VersionInfo describes an installed PHP-FPM version on Debian/Ubuntu.
type VersionInfo struct {
	Version    string            `json:"version"`
	Service    string            `json:"service"`
	Active     bool              `json:"active"`
	State      string            `json:"state"`
	SocketPath string            `json:"socket_path"`
	IniPath    string            `json:"ini_path"`
	Limits     map[string]string `json:"limits"`
	Extensions []ExtInfo         `json:"extensions"`
}

// DetectVersions scans /etc/php/ for installed PHP-FPM versions.
func DetectVersions() []VersionInfo {
	entries, err := os.ReadDir("/etc/php")
	if err != nil {
		return nil
	}
	var list []VersionInfo
	for _, e := range entries {
		if !e.IsDir() || !phpVersionRe.MatchString(e.Name()) {
			continue
		}
		ver := e.Name()
		fpmDir := filepath.Join("/etc/php", ver, "fpm")
		if _, err := os.Stat(fpmDir); err != nil {
			continue
		}
		if _, err := os.Stat("/usr/sbin/php-fpm" + ver); err != nil {
			if _, lErr := exec.LookPath("php" + ver); lErr != nil {
				continue
			}
		}
		svc := fmt.Sprintf("php%s-fpm", ver)
		st := system.CheckService(svc)
		iniPath := filepath.Join(fpmDir, "php.ini")
		list = append(list, VersionInfo{
			Version:    ver,
			Service:    svc,
			Active:     st.Active,
			State:      st.State,
			SocketPath: fmt.Sprintf("/run/php/php%s-fpm.sock", ver),
			IniPath:    iniPath,
			Limits:     ReadLimits(iniPath),
			Extensions: DetectExtensions(ver),
		})
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].Version < list[j].Version
	})
	return list
}

var trackedKeys = []string{
	"memory_limit",
	"upload_max_filesize",
	"post_max_size",
	"max_execution_time",
}

// ReadLimits extracts key PHP-FPM resource limits from php.ini.
func ReadLimits(iniPath string) map[string]string {
	limits := map[string]string{
		"memory_limit":        "128M",
		"upload_max_filesize": "2M",
		"post_max_size":       "8M",
		"max_execution_time":  "30",
	}
	data, err := os.ReadFile(iniPath)
	if err != nil {
		return limits
	}
	for _, line := range strings.Split(string(data), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, ";") {
			continue
		}
		parts := strings.SplitN(trim, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		v := strings.TrimSpace(parts[1])
		for _, tk := range trackedKeys {
			if k == tk {
				limits[tk] = v
			}
		}
	}
	return limits
}

var safeIniValRe = regexp.MustCompile(`^[0-9]+[KMGkmg]?$`)

// UpdateLimits updates basic PHP limits in /etc/php/<ver>/fpm/php.ini and reloads PHP-FPM.
func UpdateLimits(version string, updates map[string]string) error {
	if !phpVersionRe.MatchString(version) {
		return fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	iniPath := filepath.Join("/etc/php", version, "fpm", "php.ini")
	data, err := os.ReadFile(iniPath)
	if err != nil {
		return fmt.Errorf("gagal membaca %s: %w", iniPath, err)
	}

	cleanUpdates := make(map[string]string)
	for _, k := range trackedKeys {
		if v, ok := updates[k]; ok && strings.TrimSpace(v) != "" {
			v = strings.TrimSpace(v)
			if !safeIniValRe.MatchString(v) {
				return fmt.Errorf("nilai %s tidak valid: %q", k, v)
			}
			cleanUpdates[k] = v
		}
	}

	lines := strings.Split(string(data), "\n")
	applied := make(map[string]bool)
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, ";") {
			continue
		}
		parts := strings.SplitN(trim, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k := strings.TrimSpace(parts[0])
		if newVal, ok := cleanUpdates[k]; ok {
			lines[i] = fmt.Sprintf("%s = %s", k, newVal)
			applied[k] = true
		}
	}
	for k, v := range cleanUpdates {
		if !applied[k] {
			lines = append(lines, fmt.Sprintf("%s = %s", k, v))
		}
	}

	if err := os.WriteFile(iniPath, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		return err
	}
	return RestartVersion(version)
}

func RestartVersion(version string) error {
	if !phpVersionRe.MatchString(version) {
		return fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	svc := fmt.Sprintf("php%s-fpm", version)
	return system.ControlService(svc, "restart")
}

// PoolStatus returns a summary of the systemd service status for a PHP-FPM version.
func PoolStatus(version string) (string, error) {
	if !phpVersionRe.MatchString(version) {
		return "", fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	svc := fmt.Sprintf("php%s-fpm", version)
	return system.RunCommand(5*time.Second, "systemctl", "status", svc, "--no-pager", "-n", "15")
}

var commonExtensions = []struct {
	name  string
	label string
	desc  string
	match string
}{
	{"ioncube", "ionCube Loader", "Loader PHP terenkripsi (RDM, WHMCS, dll)", "ioncube"},
	{"gd", "GD", "Manipulasi gambar (JPEG/PNG/WebP)", "gd"},
	{"intl", "Intl", "Internasionalisasi & format lokal", "intl"},
	{"bcmath", "BCMath", "Perhitungan matematika presisi tinggi", "bcmath"},
	{"soap", "SOAP", "Protokol layanan web XML/SOAP", "soap"},
	{"imagick", "ImageMagick", "Pemrosesan gambar lanjutan", "imagick"},
	{"redis", "Redis", "Klien cache & session Redis", "redis"},
	{"sqlite3", "SQLite3", "Driver database SQLite", "sqlite3"},
	{"opcache", "OPcache", "Cache bytecode untuk performa PHP", "opcache"},
	{"mysql", "MySQL / MariaDB", "Driver mysqli & pdo_mysql", "mysqli"},
	{"pgsql", "PostgreSQL", "Driver pgsql & pdo_pgsql", "pgsql"},
	{"curl", "cURL", "Permintaan HTTP/HTTPS keluar", "curl"},
	{"mbstring", "Mbstring", "Dukungan string multibyte UTF-8", "mbstring"},
	{"xml", "XML", "Parser DOM & SimpleXML", "xml"},
	{"zip", "Zip", "Baca & buat arsip .zip", "zip"},
}

// DetectExtensions runs `php<ver> -m` (or checks FPM conf.d) to report installed extensions.
func DetectExtensions(version string) []ExtInfo {
	installedSet := make(map[string]bool)
	bin := "php" + version
	if _, err := exec.LookPath(bin); err == nil {
		if out, err := system.RunCommand(5*time.Second, bin, "-m"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				mod := strings.ToLower(strings.TrimSpace(line))
				if mod != "" && !strings.HasPrefix(mod, "[") {
					installedSet[mod] = true
				}
			}
		}
	}
	// Also check FPM conf.d for ioncube since CLI/FPM might differ
	if _, err := os.Stat(filepath.Join("/etc/php", version, "fpm", "conf.d", "00-ioncube.ini")); err == nil {
		installedSet["ioncube"] = true
	}

	var list []ExtInfo
	for _, ce := range commonExtensions {
		found := installedSet[ce.match]
		if ce.name == "ioncube" {
			for k := range installedSet {
				if strings.Contains(k, "ioncube") {
					found = true
					break
				}
			}
		} else if ce.name == "opcache" && installedSet["zend opcache"] {
			found = true
		}
		list = append(list, ExtInfo{
			Name:        ce.name,
			Label:       ce.label,
			Description: ce.desc,
			Installed:   found,
		})
	}
	return list
}

// InstallExtension installs an apt PHP extension or ionCube Loader for a specific PHP version and restarts PHP-FPM.
func InstallExtension(version, ext string) (string, error) {
	if !phpVersionRe.MatchString(version) {
		return "", fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	ext = strings.TrimSpace(strings.ToLower(ext))
	ext = strings.TrimPrefix(ext, "php"+version+"-")
	if !safeExtRe.MatchString(ext) {
		return "", fmt.Errorf("nama ekstensi tidak valid: %q", ext)
	}

	if ext == "ioncube" {
		return installIonCube(version)
	}

	pkg := fmt.Sprintf("php%s-%s", version, ext)
	script := fmt.Sprintf("DEBIAN_FRONTEND=noninteractive apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y %s", pkg)
	out, err := system.RunCommand(3*time.Minute, "bash", "-c", script)
	if err != nil {
		return out, fmt.Errorf("gagal memasang %s: %w", pkg, err)
	}
	_ = RestartVersion(version)
	return out, nil
}

func installIonCube(version string) (string, error) {
	arch := "x86-64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	url := fmt.Sprintf("https://downloads.ioncube.com/loader_downloads/ioncube_loaders_lin_%s.tar.gz", arch)
	script := fmt.Sprintf(`set -e
EXT_DIR="$(php%[1]s -r 'echo ini_get("extension_dir");')"
if [ -z "$EXT_DIR" ]; then
  echo "extension_dir PHP %[1]s tidak ditemukan" >&2
  exit 1
fi
cd /tmp
rm -rf ioncube ioncube.tar.gz
curl -fsSL "%[2]s" -o ioncube.tar.gz
tar -xzf ioncube.tar.gz
SO_FILE="/tmp/ioncube/ioncube_loader_lin_%[1]s.so"
if [ ! -f "$SO_FILE" ]; then
  echo "File $SO_FILE tidak tersedia untuk PHP %[1]s" >&2
  exit 1
fi
cp "$SO_FILE" "$EXT_DIR/"
echo "zend_extension=$EXT_DIR/ioncube_loader_lin_%[1]s.so" > /etc/php/%[1]s/fpm/conf.d/00-ioncube.ini
if [ -d /etc/php/%[1]s/cli/conf.d ]; then
  echo "zend_extension=$EXT_DIR/ioncube_loader_lin_%[1]s.so" > /etc/php/%[1]s/cli/conf.d/00-ioncube.ini
fi
rm -rf /tmp/ioncube /tmp/ioncube.tar.gz
`, version, url)

	out, err := system.RunCommand(2*time.Minute, "bash", "-c", script)
	if err != nil {
		return out, fmt.Errorf("gagal memasang ionCube Loader: %w", err)
	}
	if rErr := RestartVersion(version); rErr != nil {
		return out, rErr
	}
	return "ionCube Loader berhasil dipasang dan diaktifkan untuk PHP " + version, nil
}
