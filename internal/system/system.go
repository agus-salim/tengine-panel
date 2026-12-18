package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	safeServiceRe = regexp.MustCompile(`^[a-zA-Z0-9._@-]+$`)
	cpuMu         sync.Mutex
	prevCPUIdle   uint64
	prevCPUTotal  uint64
)

// AllowedServices restricts systemctl operations to known, safe service prefixes.
var AllowedServices = map[string]bool{
	"tengine":    true,
	"nginx":      true,
	"mariadb":    true,
	"mysql":      true,
	"postgresql": true,
	"php8.1-fpm": true,
	"php8.2-fpm": true,
	"php8.3-fpm": true,
	"php8.4-fpm": true,
	"php8.5-fpm": true,
	"php8.6-fpm": true,
}

type Stats struct {
	Hostname     string  `json:"hostname"`
	OS           string  `json:"os"`
	Kernel       string  `json:"kernel"`
	Arch         string  `json:"arch"`
	Uptime       string  `json:"uptime"`
	Load1        string  `json:"load_1"`
	Load5        string  `json:"load_5"`
	Load15       string  `json:"load_15"`
	CPUCores     int     `json:"cpu_cores"`
	CPUPercent   float64 `json:"cpu_percent"`
	MemTotalMB   uint64  `json:"mem_total_mb"`
	MemUsedMB    uint64  `json:"mem_used_mb"`
	MemPercent   float64 `json:"mem_percent"`
	DiskTotalGB  float64 `json:"disk_total_gb"`
	DiskUsedGB   float64 `json:"disk_used_gb"`
	DiskPercent  float64 `json:"disk_percent"`
}

type ServiceStatus struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Active bool   `json:"active"`
	State  string `json:"state"`
}

// RunCommand executes a command with a timeout and without invoking a shell.
func RunCommand(timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	out := strings.TrimSpace(stdout.String())
	errOut := strings.TrimSpace(stderr.String())
	if err != nil {
		if errOut != "" {
			return out, fmt.Errorf("%w: %s", err, errOut)
		}
		return out, err
	}
	if out == "" && errOut != "" {
		return errOut, nil
	}
	return out, nil
}

// GetStats gathers OS, uptime, CPU load, RAM, and root disk statistics.
func GetStats() Stats {
	host, _ := os.Hostname()
	st := Stats{
		Hostname: host,
		OS:       readOSRelease(),
		Kernel:   runtime.GOOS,
		Arch:     runtime.GOARCH,
		CPUCores: runtime.NumCPU(),
		Uptime:   readUptime(),
	}
	st.Load1, st.Load5, st.Load15 = readLoadAvg()
	st.CPUPercent = readCPUPercent()
	st.MemTotalMB, st.MemUsedMB, st.MemPercent = readMemInfo()
	st.DiskTotalGB, st.DiskUsedGB, st.DiskPercent = readDiskUsage("/")
	if out, err := RunCommand(3*time.Second, "uname", "-r"); err == nil && out != "" {
		st.Kernel = out
	}
	return st
}

func readOSRelease() string {
	data, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return fmt.Sprintf("%s (%s)", runtime.GOOS, runtime.GOARCH)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			val := strings.TrimPrefix(line, "PRETTY_NAME=")
			val = strings.Trim(val, `"'`)
			return strings.ReplaceAll(val, " GNU/Linux", "")
		}
	}
	return "Debian/Ubuntu Linux"
}

func readUptime() string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "-"
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "-"
	}
	secsFloat, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "-"
	}
	d := time.Duration(secsFloat) * time.Second
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%dd %dh %dm", days, hours, mins)
	}
	return fmt.Sprintf("%dh %dm", hours, mins)
}

func readLoadAvg() (string, string, string) {
	data, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return "0.00", "0.00", "0.00"
	}
	f := strings.Fields(string(data))
	if len(f) < 3 {
		return "0.00", "0.00", "0.00"
	}
	return f[0], f[1], f[2]
}

func readCPUPercent() float64 {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "cpu ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			break
		}
		var total, idle uint64
		for i := 1; i < len(fields); i++ {
			v, _ := strconv.ParseUint(fields[i], 10, 64)
			total += v
			if i == 4 || i == 5 { // idle + iowait
				idle += v
			}
		}
		cpuMu.Lock()
		defer cpuMu.Unlock()
		if prevCPUTotal == 0 || total <= prevCPUTotal {
			prevCPUTotal = total
			prevCPUIdle = idle
			return 0
		}
		deltaTotal := total - prevCPUTotal
		deltaIdle := idle - prevCPUIdle
		prevCPUTotal = total
		prevCPUIdle = idle
		if deltaTotal == 0 {
			return 0
		}
		pct := (float64(deltaTotal-deltaIdle) / float64(deltaTotal)) * 100
		if pct < 0 {
			return 0
		}
		return pct
	}
	return 0
}

func readMemInfo() (totalMB, usedMB uint64, pct float64) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, 0
	}
	var totalKB, freeKB, availKB, buffersKB, cachedKB, sReclaimKB, shmemKB uint64
	for _, line := range strings.Split(string(data), "\n") {
		parts := strings.Fields(line)
		if len(parts) < 2 {
			continue
		}
		val, _ := strconv.ParseUint(parts[1], 10, 64)
		switch parts[0] {
		case "MemTotal:":
			totalKB = val
		case "MemFree:":
			freeKB = val
		case "MemAvailable:":
			availKB = val
		case "Buffers:":
			buffersKB = val
		case "Cached:":
			cachedKB = val
		case "SReclaimable:":
			sReclaimKB = val
		case "Shmem:":
			shmemKB = val
		}
	}
	if totalKB == 0 {
		return 0, 0, 0
	}
	// Match htop's used memory calculation: MemTotal - MemFree - Buffers - Cached - SReclaimable + Shmem
	reclaimable := freeKB + buffersKB + cachedKB + sReclaimKB
	var usedKB uint64
	if reclaimable > shmemKB && totalKB > (reclaimable-shmemKB) {
		usedKB = totalKB - (reclaimable - shmemKB)
	} else {
		usedKB = totalKB - availKB
	}
	totalMB = totalKB / 1024
	usedMB = usedKB / 1024
	pct = (float64(usedKB) / float64(totalKB)) * 100
	return totalMB, usedMB, pct
}

// CheckService queries systemd for a service's active state.
func CheckService(name string) ServiceStatus {
	st := ServiceStatus{Name: name, Label: name, State: "not-found"}
	if !safeServiceRe.MatchString(name) {
		return st
	}
	out, err := RunCommand(3*time.Second, "systemctl", "is-active", name)
	if out != "" {
		st.State = out
	} else if err != nil {
		st.State = "inactive"
	}
	st.Active = st.State == "active"
	return st
}

// ControlService runs start, stop, restart, or reload on an allowlisted systemd unit.
func ControlService(name, action string) error {
	if !AllowedServices[name] {
		return fmt.Errorf("service %q tidak diizinkan", name)
	}
	switch action {
	case "start", "stop", "restart", "reload":
	default:
		return errors.New("aksi service tidak valid")
	}
	_, err := RunCommand(15*time.Second, "systemctl", action, name)
	return err
}

// TailFile returns the last N lines of a log file safely.
func TailFile(path string, lines int) (string, error) {
	if lines <= 0 || lines > 500 {
		lines = 100
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	all := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(all) > lines {
		all = all[len(all)-lines:]
	}
	return strings.Join(all, "\n"), nil
}

// GetTimezone returns the active IANA timezone name.
func GetTimezone() string {
	if data, err := os.ReadFile("/etc/timezone"); err == nil {
		if tz := strings.TrimSpace(string(data)); tz != "" {
			return tz
		}
	}
	return time.Local.String()
}

// SetTimezone validates an IANA timezone, applies it to Go's time.Local, and updates OS timedatectl.
func SetTimezone(tz string) error {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return errors.New("zona waktu tidak boleh kosong")
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return fmt.Errorf("zona waktu tidak valid: %w", err)
	}
	time.Local = loc
	_ = os.Setenv("TZ", tz)
	_, _ = RunCommand(5*time.Second, "timedatectl", "set-timezone", tz)
	return nil
}
