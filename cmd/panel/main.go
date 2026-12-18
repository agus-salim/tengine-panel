package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/agus-salim/tengine-panel/internal/auth"
	"github.com/agus-salim/tengine-panel/internal/config"
	"github.com/agus-salim/tengine-panel/internal/server"
	"github.com/agus-salim/tengine-panel/internal/store"
	"github.com/agus-salim/tengine-panel/internal/system"
	"github.com/agus-salim/tengine-panel/internal/updater"
)

var version = "1.3.18"

func main() {
	cfgPath := flag.String("config", "/etc/tengine-panel/config.json", "Path to config JSON")
	listenOverride := flag.String("listen", "", "Override listen address (e.g. 127.0.0.1:8443)")
	resetAdminPass := flag.String("reset-password", "", "Reset password for 'admin' user and exit")
	doUpdate := flag.Bool("update", false, "Update tengine-panel to the latest GitHub release and exit")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("tengine-panel v%s\n", version)
		return
	}
	if *doUpdate {
		info, err := updater.SelfUpdate(version)
		if err != nil {
			log.Fatalf("gagal update: %v", err)
		}
		if !info.HasUpdate {
			fmt.Printf("Sudah menggunakan versi terbaru (v%s).\n", info.CurrentVersion)
		} else {
			fmt.Printf("Berhasil diperbarui dari v%s ke v%s. Silakan restart service: systemctl restart tengine-panel\n", info.CurrentVersion, info.LatestVersion)
		}
		return
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("gagal memuat konfigurasi: %v", err)
	}
	if *listenOverride != "" {
		cfg.ListenAddr = *listenOverride
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		log.Fatalf("gagal membuka database SQLite (%s): %v", cfg.DBPath, err)
	}
	defer st.Close()

	if tz, err := st.GetSetting("timezone"); err == nil && tz != "" {
		_ = system.SetTimezone(tz)
	}

	srv, err := server.New(cfg, st, version)
	if err != nil {
		log.Fatalf("gagal inisialisasi server: %v", err)
	}

	if *resetAdminPass != "" {
		hash, err := auth.HashPassword(*resetAdminPass)
		if err != nil {
			log.Fatalf("password tidak valid: %v", err)
		}
		if _, err := st.GetUserByUsername("admin"); err != nil {
			if err := st.CreateUser("admin", hash, "admin"); err != nil {
				log.Fatalf("gagal membuat user admin: %v", err)
			}
		} else {
			if err := st.UpdateUserPassword("admin", hash); err != nil {
				log.Fatalf("gagal memperbarui password admin: %v", err)
			}
		}
		fmt.Println("Password user 'admin' berhasil diperbarui.")
		return
	}

	if genPass, err := srv.AuthManager().EnsureDefaultAdmin(); err != nil {
		log.Fatalf("gagal inisialisasi akun admin: %v", err)
	} else if genPass != "" {
		fmt.Fprintf(os.Stderr, "====================================================\n")
		fmt.Fprintf(os.Stderr, "Akun admin awal dibuat:\n")
		fmt.Fprintf(os.Stderr, "  Username : admin\n")
		fmt.Fprintf(os.Stderr, "  Password : %s\n", genPass)
		fmt.Fprintf(os.Stderr, "Segera ubah password setelah login pertama!\n")
		fmt.Fprintf(os.Stderr, "====================================================\n")
	}

	httpServer := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	log.Printf("tengine-panel v%s berjalan di http://%s", version, cfg.ListenAddr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}
