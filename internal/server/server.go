package server

import (
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/agus-salim/tengine-panel/internal/apps"
	"github.com/agus-salim/tengine-panel/internal/auth"
	"github.com/agus-salim/tengine-panel/internal/backup"
	"github.com/agus-salim/tengine-panel/internal/config"
	"github.com/agus-salim/tengine-panel/internal/database"
	"github.com/agus-salim/tengine-panel/internal/filemanager"
	"github.com/agus-salim/tengine-panel/internal/php"
	"github.com/agus-salim/tengine-panel/internal/ssl"
	"github.com/agus-salim/tengine-panel/internal/store"
	"github.com/agus-salim/tengine-panel/internal/system"
	"github.com/agus-salim/tengine-panel/internal/tengine"
	"github.com/agus-salim/tengine-panel/internal/updater"
	"github.com/agus-salim/tengine-panel/web"
)

type Server struct {
	version string
	cfg     *config.Config
	store   *store.Store
	auth    *auth.Manager
	apps    *apps.Manager
	tengine *tengine.Manager
	ssl     *ssl.Manager
	fm      *filemanager.Manager
	backup  *backup.Manager
	tmpl    *template.Template
	mux     *http.ServeMux
}

func New(cfg *config.Config, st *store.Store, version string) (*Server, error) {
	fm, err := filemanager.NewManager(cfg.FileManagerRoot)
	if err != nil {
		return nil, err
	}
	tm := tengine.NewManager(cfg, st)
	tmpl, err := template.ParseFS(web.FS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}

	s := &Server{
		version: version,
		cfg:     cfg,
		store:   st,
		auth:    auth.NewManager(st),
		apps:    apps.NewManager(),
		tengine: tm,
		ssl:     ssl.NewManager(cfg, st, tm),
		fm:      fm,
		backup:  backup.NewManager(cfg, st),
		tmpl:    tmpl,
		mux:     http.NewServeMux(),
	}
	s.routes()
	return s, nil
}

func (s *Server) AuthManager() *auth.Manager {
	return s.auth
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		s.mux.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	assetsFS, _ := fs.Sub(web.FS, "assets")
	s.mux.Handle("/assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetsFS))))

	s.mux.HandleFunc("/login", s.handleLogin)
	s.mux.HandleFunc("/logout", s.auth.RequireAuth(s.handleLogout))

	s.mux.HandleFunc("/", s.auth.RequireAuth(s.handleDashboard))
	s.mux.HandleFunc("/sites", s.auth.RequireAuth(s.handleSites))
	s.mux.HandleFunc("/sites/save", s.auth.RequireAuth(s.handleSiteSave))
	s.mux.HandleFunc("/sites/delete", s.auth.RequireAuth(s.handleSiteDelete))
	s.mux.HandleFunc("/sites/purge-cache", s.auth.RequireAuth(s.handleSitePurgeCache))

	s.mux.HandleFunc("/apps", s.auth.RequireAuth(s.handleApps))
	s.mux.HandleFunc("/api/apps/action", s.auth.RequireAuth(s.apiAppsAction))
	s.mux.HandleFunc("/api/apps/status", s.auth.RequireAuth(s.apiAppsStatus))
	s.mux.HandleFunc("/api/apps/check-updates", s.auth.RequireAuth(s.apiAppsCheckUpdates))

	s.mux.HandleFunc("/php", s.auth.RequireAuth(s.handlePHP))
	s.mux.HandleFunc("/php/limits", s.auth.RequireAuth(s.handlePHPLimits))
	s.mux.HandleFunc("/php/install-ext", s.auth.RequireAuth(s.handlePHPInstallExt))

	s.mux.HandleFunc("/databases", s.auth.RequireAuth(s.handleDatabases))
	s.mux.HandleFunc("/databases/create", s.auth.RequireAuth(s.handleDatabaseCreate))
	s.mux.HandleFunc("/databases/delete", s.auth.RequireAuth(s.handleDatabaseDelete))
	s.mux.HandleFunc("/databases/delete-user", s.auth.RequireAuth(s.handleDatabaseDeleteUser))
	s.mux.HandleFunc("/databases/update-password", s.auth.RequireAuth(s.handleDatabaseUpdatePassword))
	s.mux.HandleFunc("/databases/export", s.auth.RequireAuth(s.handleDatabaseExport))
	s.mux.HandleFunc("/databases/import", s.auth.RequireAuth(s.handleDatabaseImport))
	s.mux.HandleFunc("/databases/adminer", s.auth.RequireAuth(s.handleDatabaseAdminer))
	s.mux.HandleFunc("/_adminer/", s.handleAdminerProxy)

	s.mux.HandleFunc("/ssl", s.auth.RequireAuth(s.handleSSL))
	s.mux.HandleFunc("/ssl/issue", s.auth.RequireAuth(s.handleSSLIssue))
	s.mux.HandleFunc("/ssl/renew", s.auth.RequireAuth(s.handleSSLRenew))
	s.mux.HandleFunc("/ssl/revoke", s.auth.RequireAuth(s.handleSSLRevoke))

	s.mux.HandleFunc("/files", s.auth.RequireAuth(s.handleFiles))
	s.mux.HandleFunc("/files/upload", s.auth.RequireAuth(s.handleFileUpload))
	s.mux.HandleFunc("/files/download", s.auth.RequireAuth(s.handleFileDownload))
	s.mux.HandleFunc("/files/save-text", s.auth.RequireAuth(s.handleFileSaveText))

	s.mux.HandleFunc("/backups", s.auth.RequireAuth(s.handleBackups))
	s.mux.HandleFunc("/backups/create", s.auth.RequireAuth(s.handleBackupCreate))
	s.mux.HandleFunc("/backups/gdrive", s.auth.RequireAuth(s.handleBackupGDrive))
	s.mux.HandleFunc("/backups/download", s.auth.RequireAuth(s.handleBackupDownload))
	s.mux.HandleFunc("/backups/delete", s.auth.RequireAuth(s.handleBackupDelete))

	s.mux.HandleFunc("/settings", s.auth.RequireAuth(s.handleSettings))
	s.mux.HandleFunc("/settings/password", s.auth.RequireAuth(s.handleChangePassword))
	s.mux.HandleFunc("/settings/timezone", s.auth.RequireAuth(s.handleSettingsTimezone))
	s.mux.HandleFunc("/settings/client-max-body-size", s.auth.RequireAuth(s.handleSettingsClientMaxBodySize))
	s.mux.HandleFunc("/settings/panel-domain", s.auth.RequireAuth(s.handlePanelDomain))
	s.mux.HandleFunc("/api/panel/check-update", s.auth.RequireAuth(s.apiCheckUpdate))
	s.mux.HandleFunc("/api/panel/update", s.auth.RequireAuth(s.apiSelfUpdate))

	// JSON APIs
	s.mux.HandleFunc("/api/stats", s.auth.RequireAuth(s.apiStats))
	s.mux.HandleFunc("/api/service", s.auth.RequireAuth(s.apiServiceControl))
	s.mux.HandleFunc("/api/tengine/test", s.auth.RequireAuth(s.apiTengineTest))
	s.mux.HandleFunc("/api/files/create", s.auth.RequireAuth(s.apiFileCreate))
	s.mux.HandleFunc("/api/files/rename", s.auth.RequireAuth(s.apiFileRename))
	s.mux.HandleFunc("/api/files/delete", s.auth.RequireAuth(s.apiFileDelete))
	s.mux.HandleFunc("/api/files/compress", s.auth.RequireAuth(s.apiFileCompress))
	s.mux.HandleFunc("/api/files/extract", s.auth.RequireAuth(s.apiFileExtract))
	s.mux.HandleFunc("/api/files/upload", s.auth.RequireAuth(s.apiFileUpload))
	s.mux.HandleFunc("/api/files/fix-permissions", s.auth.RequireAuth(s.apiFileFixPermissions))
	s.mux.HandleFunc("/api/files/chmod", s.auth.RequireAuth(s.apiFileChmod))
	s.mux.HandleFunc("/api/files/move", s.auth.RequireAuth(s.apiFileMove))
	s.mux.HandleFunc("/api/backups/gdrive/test", s.auth.RequireAuth(s.apiGDriveTest))
	s.mux.HandleFunc("/api/backups/gdrive/create-folder", s.auth.RequireAuth(s.apiGDriveCreateFolder))
	s.mux.HandleFunc("/api/backups/gdrive/device-code", s.auth.RequireAuth(s.apiGDriveDeviceCode))
	s.mux.HandleFunc("/api/backups/gdrive/device-poll", s.auth.RequireAuth(s.apiGDriveDevicePoll))
}

func (s *Server) baseData(r *http.Request, title, active string) map[string]any {
	sess := s.auth.GetSession(r)
	username, csrf := "", ""
	if sess != nil {
		username = sess.Username
		csrf = sess.CSRFToken
	}
	return map[string]any{
		"Title":     title,
		"Active":    active,
		"Username":  username,
		"CSRFToken": csrf,
		"Version":   s.version,
		"NavStats":  system.GetStats(),
		"Flash":     r.URL.Query().Get("flash"),
		"Error":     r.URL.Query().Get("error"),
	}
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func redirectMsg(w http.ResponseWriter, r *http.Request, path, key, msg string) {
	http.Redirect(w, r, path+"?"+key+"="+url.QueryEscape(msg), http.StatusSeeOther)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// --- Auth ---

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if s.auth.GetSession(r) != nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		s.render(w, "login.html", map[string]any{"Error": "", "Version": s.version})
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	_, err := s.auth.Login(w, r, r.FormValue("username"), r.FormValue("password"))
	if err != nil {
		s.render(w, "login.html", map[string]any{"Error": err.Error(), "Version": s.version})
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.auth.Logout(w, r)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- Dashboard ---

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data := s.baseData(r, "Dashboard Server", "dashboard")
	data["Stats"] = system.GetStats()

	tengineSvc := system.CheckService("tengine")
	if tengineSvc.State == "not-found" {
		tengineSvc = system.CheckService("nginx")
	}
	tengineSvc.Label = "Tengine Web Server"

	mariadbSvc := system.CheckService("mariadb")
	if mariadbSvc.State == "not-found" {
		mariadbSvc = system.CheckService("mysql")
	}
	mariadbSvc.Label = "MariaDB / MySQL"

	pgSvc := system.CheckService("postgresql")
	pgSvc.Label = "PostgreSQL"

	services := []system.ServiceStatus{tengineSvc, mariadbSvc, pgSvc}
	for _, pv := range php.DetectVersions() {
		services = append(services, system.ServiceStatus{
			Name:   pv.Service,
			Label:  "PHP " + pv.Version + " FPM",
			Active: pv.Active,
			State:  pv.State,
		})
	}
	data["Services"] = services

	sites, _ := s.store.ListSites()
	var siteActive, siteSSL int
	for _, st := range sites {
		if st.Enabled {
			siteActive++
		}
		if st.SSLEnabled {
			siteSSL++
		}
	}
	data["SiteTotal"] = len(sites)
	data["SiteActive"] = siteActive
	data["SiteSSL"] = siteSSL

	var appInstalled int
	for _, a := range s.apps.ListApps() {
		if a.Installed {
			appInstalled++
		}
	}
	var svcActive int
	for _, sv := range services {
		if sv.Active {
			svcActive++
		}
	}
	data["AppInstalled"] = appInstalled
	data["ServiceActive"] = svcActive
	data["ServiceTotal"] = len(services)

	errLog, err := system.TailFile(filepath.Join(s.cfg.TengineLogDir, "error.log"), 100)
	if err != nil {
		errLog = "(Log belum tersedia: " + err.Error() + ")"
	}
	accLog, err := system.TailFile(filepath.Join(s.cfg.TengineLogDir, "access.log"), 100)
	if err != nil {
		accLog = "(Log belum tersedia: " + err.Error() + ")"
	}
	data["ErrorLog"] = errLog
	data["AccessLog"] = accLog

	s.render(w, "dashboard.html", data)
}

// --- Sites ---

func (s *Server) handleSites(w http.ResponseWriter, r *http.Request) {
	data := s.baseData(r, "Manajemen Situs", "sites")
	sites, _ := s.store.ListSites()
	data["Sites"] = sites
	data["PHPVersions"] = php.DetectVersions()
	data["WorkerProcesses"] = s.tengine.GetWorkerProcesses()
	s.render(w, "sites.html", data)
}

func (s *Server) handleSiteSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/sites", http.StatusSeeOther)
		return
	}
	domain := strings.TrimSpace(strings.ToLower(r.FormValue("domain")))
	existing, _ := s.store.GetSiteByDomain(domain)
	site := &store.Site{
		Domain:      domain,
		Aliases:     strings.TrimSpace(r.FormValue("aliases")),
		RootPath:    strings.TrimSpace(r.FormValue("root_path")),
		SiteType:    r.FormValue("site_type"),
		PHPVersion:  r.FormValue("php_version"),
		ProxyPass:   strings.TrimSpace(r.FormValue("proxy_pass")),
		RewriteMode:   r.FormValue("rewrite_mode"),
		CustomRules:   r.FormValue("custom_rules"),
		FastCGICache:  r.FormValue("fastcgi_cache") == "1",
		ExpiresHeader: r.FormValue("expires_header"),
		Enabled:       r.FormValue("enabled") == "1",
	}
	if workers := strings.TrimSpace(r.FormValue("worker_processes")); workers != "" {
		if err := s.tengine.SetWorkerProcesses(workers); err != nil {
			redirectMsg(w, r, "/sites", "error", err.Error())
			return
		}
	}
	if existing != nil {
		site.SSLEnabled = existing.SSLEnabled
		site.ForceHTTPS = existing.ForceHTTPS
	}
	if err := s.tengine.CreateOrUpdateSite(site); err != nil {
		redirectMsg(w, r, "/sites", "error", err.Error())
		return
	}
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "site_save", domain, "ok", auth.ClientIP(r))
	redirectMsg(w, r, "/sites", "flash", "Situs "+domain+" berhasil disimpan dan diterapkan.")
}

func (s *Server) handleSiteDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/sites", http.StatusSeeOther)
		return
	}
	domain := strings.TrimSpace(r.FormValue("domain"))
	if err := s.tengine.DeleteSite(domain, false); err != nil {
		redirectMsg(w, r, "/sites", "error", err.Error())
		return
	}
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "site_delete", domain, "ok", auth.ClientIP(r))
	redirectMsg(w, r, "/sites", "flash", "Situs "+domain+" dihapus dari Tengine.")
}

func (s *Server) handleSitePurgeCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/sites", http.StatusSeeOther)
		return
	}
	if err := s.tengine.PurgeFastCGICache(); err != nil {
		redirectMsg(w, r, "/sites", "error", err.Error())
		return
	}
	redirectMsg(w, r, "/sites", "flash", "FastCGI Cache Tengine berhasil dibersihkan.")
}

// --- PHP ---

func (s *Server) handlePHP(w http.ResponseWriter, r *http.Request) {
	data := s.baseData(r, "Manajemen PHP", "php")
	data["PHPVersions"] = php.DetectVersions()
	s.render(w, "php.html", data)
}

func (s *Server) handlePHPInstallExt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/php", http.StatusSeeOther)
		return
	}
	ver := r.FormValue("version")
	ext := r.FormValue("extension")
	if _, err := php.InstallExtension(ver, ext); err != nil {
		redirectMsg(w, r, "/php", "error", err.Error())
		return
	}
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "php_install_ext", "php"+ver+"-"+ext, "ok", auth.ClientIP(r))
	redirectMsg(w, r, "/php", "flash", "Ekstensi "+ext+" berhasil dipasang untuk PHP "+ver+".")
}

func (s *Server) handlePHPLimits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/php", http.StatusSeeOther)
		return
	}
	ver := r.FormValue("version")
	updates := map[string]string{
		"memory_limit":        r.FormValue("memory_limit"),
		"upload_max_filesize": r.FormValue("upload_max_filesize"),
		"post_max_size":       r.FormValue("post_max_size"),
		"max_execution_time":  r.FormValue("max_execution_time"),
	}
	if err := php.UpdateLimits(ver, updates); err != nil {
		redirectMsg(w, r, "/php", "error", err.Error())
		return
	}
	redirectMsg(w, r, "/php", "flash", "Konfigurasi PHP "+ver+" diperbarui dan service di-restart.")
}

// --- Databases ---

func (s *Server) handleDatabases(w http.ResponseWriter, r *http.Request) {
	siteDomain := strings.TrimSpace(r.URL.Query().Get("site"))
	title := "Manajemen Database"
	if siteDomain != "" {
		title = "Database — " + siteDomain
	}
	data := s.baseData(r, title, "sites")
	data["SiteDomain"] = siteDomain
	suggested := ""
	if siteDomain != "" {
		suggested = strings.NewReplacer(".", "_", "-", "_").Replace(siteDomain)
	}
	data["SuggestedDB"] = suggested
	siteDBs, _ := s.store.ListSiteDatabases(siteDomain)
	data["SiteDatabases"] = siteDBs
	data["AdminerInstalled"] = apps.IsAdminerInstalled()
	data["Engines"] = []database.EngineStatus{
		database.GetMariaDBStatus(),
		database.GetPostgresStatus(),
	}
	s.render(w, "databases.html", data)
}

func dbRedirectURL(site, key, msg string) string {
	u := "/databases?"
	if site != "" {
		u += "site=" + url.QueryEscape(site) + "&"
	}
	return u + key + "=" + url.QueryEscape(msg)
}

func (s *Server) handleDatabaseCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/sites", http.StatusSeeOther)
		return
	}
	site := strings.TrimSpace(r.FormValue("site"))
	engine := r.FormValue("engine")
	dbName := strings.TrimSpace(r.FormValue("db_name"))
	dbUser := strings.TrimSpace(r.FormValue("db_user"))
	dbPass := r.FormValue("db_pass")
	generated := false
	if dbUser != "" && dbPass == "" {
		tok, _ := auth.RandomToken(10)
		dbPass = tok
		generated = true
	}
	if err := database.CreateDatabase(engine, dbName, dbUser, dbPass); err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	if site != "" {
		_ = s.store.AddSiteDatabase(site, engine, dbName, dbUser, dbPass)
	}
	msg := "Database " + dbName + " berhasil dibuat."
	if generated {
		msg += " Password acak user " + dbUser + ": " + dbPass
	}
	http.Redirect(w, r, dbRedirectURL(site, "flash", msg), http.StatusSeeOther)
}

func (s *Server) handleDatabaseDelete(w http.ResponseWriter, r *http.Request) {
	site := strings.TrimSpace(r.FormValue("site"))
	engine := r.FormValue("engine")
	dbName := r.FormValue("db_name")
	if err := database.DeleteDatabase(engine, dbName); err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	_ = s.store.DeleteSiteDatabase(engine, dbName)
	http.Redirect(w, r, dbRedirectURL(site, "flash", "Database "+dbName+" berhasil dihapus."), http.StatusSeeOther)
}

func (s *Server) handleDatabaseDeleteUser(w http.ResponseWriter, r *http.Request) {
	site := strings.TrimSpace(r.FormValue("site"))
	if err := database.DeleteUser(r.FormValue("engine"), r.FormValue("username")); err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, dbRedirectURL(site, "flash", "User database berhasil dihapus."), http.StatusSeeOther)
}

func (s *Server) handleDatabaseUpdatePassword(w http.ResponseWriter, r *http.Request) {
	site := strings.TrimSpace(r.FormValue("site"))
	engine := r.FormValue("engine")
	username := r.FormValue("username")
	newPass := r.FormValue("new_password")
	if err := database.UpdateUserPassword(engine, username, newPass); err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	_ = s.store.UpdateSiteDatabasePassword(engine, username, newPass)
	http.Redirect(w, r, dbRedirectURL(site, "flash", "Password user "+username+" berhasil diperbarui."), http.StatusSeeOther)
}

func (s *Server) handleDatabaseExport(w http.ResponseWriter, r *http.Request) {
	engine := r.URL.Query().Get("engine")
	dbName := r.URL.Query().Get("db_name")
	data, err := database.ExportDatabase(engine, dbName)
	if err != nil {
		http.Error(w, "Gagal ekspor database: "+err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/sql")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", dbName+".sql"))
	_, _ = w.Write(data)
}

func (s *Server) handleDatabaseImport(w http.ResponseWriter, r *http.Request) {
	site := strings.TrimSpace(r.FormValue("site"))
	engine := r.FormValue("engine")
	dbName := r.FormValue("db_name")
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	f, _, err := r.FormFile("sql_file")
	if err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	defer f.Close()
	sqlBytes, err := io.ReadAll(io.LimitReader(f, 64<<20))
	if err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	if err := database.ImportDatabase(engine, dbName, sqlBytes); err != nil {
		http.Redirect(w, r, dbRedirectURL(site, "error", err.Error()), http.StatusSeeOther)
		return
	}
	if engine == "postgresql" {
		if rec, err := s.store.GetSiteDatabase(engine, dbName); err == nil && rec.DBUser != "" {
			_ = database.GrantPostgresAppPrivileges(dbName, rec.DBUser)
		}
	}
	http.Redirect(w, r, dbRedirectURL(site, "flash", "Database "+dbName+" berhasil diimpor."), http.StatusSeeOther)
}

func (s *Server) handleDatabaseAdminer(w http.ResponseWriter, r *http.Request) {
	if !apps.IsAdminerInstalled() {
		http.Error(w, "Adminer belum terpasang. Pasang terlebih dahulu di menu Aplikasi.", http.StatusNotFound)
		return
	}
	engine := r.URL.Query().Get("engine")
	dbName := r.URL.Query().Get("db_name")
	rec, err := s.store.GetSiteDatabase(engine, dbName)
	if err != nil {
		http.Error(w, "Database tidak ditemukan", http.StatusNotFound)
		return
	}
	if rec.DBPass == "" {
		http.Redirect(w, r, dbRedirectURL(rec.Domain, "error", "Password DB belum tersimpan untuk auto-login Adminer. Klik ikon gembok (Edit Password) terlebih dahulu untuk menyetel password."), http.StatusSeeOther)
		return
	}
	driver := "pgsql"
	if engine == "mariadb" {
		driver = "server"
	}
	actionURL := fmt.Sprintf("/_adminer/?%s=127.0.0.1&username=%s&db=%s",
		url.QueryEscape(driver),
		url.QueryEscape(rec.DBUser),
		url.QueryEscape(rec.DBName),
	)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = fmt.Fprintf(w, `<!DOCTYPE html><html><body onload="document.forms[0].submit()">
<form method="POST" action="%s">
<input type="hidden" name="auth[driver]" value="%s" />
<input type="hidden" name="auth[server]" value="127.0.0.1" />
<input type="hidden" name="auth[username]" value="%s" />
<input type="hidden" name="auth[password]" value="%s" />
<input type="hidden" name="auth[db]" value="%s" />
<input type="hidden" name="auth[permanent]" value="1" />
<noscript><button type="submit">Masuk ke Adminer</button></noscript>
</form></body></html>`,
		html.EscapeString(actionURL),
		html.EscapeString(driver),
		html.EscapeString(rec.DBUser),
		html.EscapeString(rec.DBPass),
		html.EscapeString(rec.DBName),
	)
}

func (s *Server) handleAdminerProxy(w http.ResponseWriter, r *http.Request) {
	if s.auth.GetSession(r) == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	target, _ := url.Parse("http://127.0.0.1:8444")
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ServeHTTP(w, r)
}

// --- SSL ---

func (s *Server) handleSSL(w http.ResponseWriter, r *http.Request) {
	data := s.baseData(r, "SSL Let's Encrypt", "ssl")
	sites, _ := s.store.ListSites()
	var certs []ssl.CertInfo
	for _, st := range sites {
		certs = append(certs, s.ssl.GetCertInfo(st.Domain))
	}
	data["Sites"] = sites
	data["Certs"] = certs
	data["CertbotInstalled"] = s.ssl.CertbotInstalled()
	s.render(w, "ssl.html", data)
}

func (s *Server) handleSSLIssue(w http.ResponseWriter, r *http.Request) {
	domain := r.FormValue("domain")
	email := r.FormValue("email")
	force := r.FormValue("force_https") == "1"
	dest := "/ssl"
	if r.FormValue("redirect") == "/sites" {
		dest = "/sites"
	}
	if _, err := s.ssl.Issue(domain, email, force); err != nil {
		redirectMsg(w, r, dest, "error", err.Error())
		return
	}
	redirectMsg(w, r, dest, "flash", "Sertifikat SSL untuk "+domain+" berhasil diterbitkan & dipasang.")
}

func (s *Server) handleSSLRenew(w http.ResponseWriter, r *http.Request) {
	if _, err := s.ssl.RenewAll(); err != nil {
		redirectMsg(w, r, "/ssl", "error", err.Error())
		return
	}
	redirectMsg(w, r, "/ssl", "flash", "Pembaruan sertifikat SSL selesai.")
}

func (s *Server) handleSSLRevoke(w http.ResponseWriter, r *http.Request) {
	domain := r.FormValue("domain")
	if _, err := s.ssl.Revoke(domain); err != nil {
		redirectMsg(w, r, "/ssl", "error", err.Error())
		return
	}
	redirectMsg(w, r, "/ssl", "flash", "Sertifikat SSL untuk "+domain+" telah dicabut.")
}

// --- File Manager ---

func (s *Server) handleFiles(w http.ResponseWriter, r *http.Request) {
	data := s.baseData(r, "File Manager", "files")
	curPath := strings.Trim(strings.ReplaceAll(r.URL.Query().Get("path"), "\\", "/"), "/")
	entries, err := s.fm.List(curPath)
	if err != nil {
		data["Error"] = err.Error()
	}
	parent := ""
	if curPath != "" {
		p := filepath.ToSlash(filepath.Dir(curPath))
		if p != "." {
			parent = p
		}
	}
	if editFile := r.URL.Query().Get("edit"); editFile != "" {
		content, eErr := s.fm.ReadText(editFile)
		if eErr != nil {
			data["Error"] = eErr.Error()
		} else {
			data["EditFile"] = editFile
			data["EditContent"] = content
		}
	}
	data["Root"] = s.fm.Root()
	data["CurrentPath"] = curPath
	data["ParentPath"] = parent
	data["Entries"] = entries
	s.render(w, "files.html", data)
}

func (s *Server) handleFileUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(64 << 20); err != nil {
		redirectMsg(w, r, "/files", "error", err.Error())
		return
	}
	dir := r.FormValue("dir")
	f, hdr, err := r.FormFile("file")
	if err != nil {
		redirectMsg(w, r, "/files", "error", err.Error())
		return
	}
	defer f.Close()
	if err := s.fm.SaveUpload(dir, hdr.Filename, f); err != nil {
		redirectMsg(w, r, "/files", "error", err.Error())
		return
	}
	http.Redirect(w, r, "/files?path="+url.QueryEscape(dir)+"&flash="+url.QueryEscape("File berhasil diunggah"), http.StatusSeeOther)
}

func (s *Server) handleFileDownload(w http.ResponseWriter, r *http.Request) {
	rel := r.URL.Query().Get("path")
	full, err := s.fm.Resolve(rel)
	if err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(full)))
	http.ServeFile(w, r, full)
}

func (s *Server) handleFileSaveText(w http.ResponseWriter, r *http.Request) {
	path := r.FormValue("path")
	dir := r.FormValue("dir")
	if err := s.fm.WriteText(path, r.FormValue("content")); err != nil {
		redirectMsg(w, r, "/files", "error", err.Error())
		return
	}
	http.Redirect(w, r, "/files?path="+url.QueryEscape(dir)+"&flash="+url.QueryEscape("File disimpan"), http.StatusSeeOther)
}

// --- Backups ---

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	data := s.baseData(r, "Backup Lokal & Google Drive", "backups")
	sites, _ := s.store.ListSites()
	backups, _ := s.store.ListBackups()
	gCfg, _ := s.backup.LoadGDriveConfig()
	sched, _ := s.store.GetSetting("backup_schedule")
	if sched == "" {
		sched = "disabled"
	}
	data["Sites"] = sites
	data["Backups"] = backups
	data["GDrive"] = gCfg
	data["Schedule"] = sched
	s.render(w, "backups.html", data)
}

func (s *Server) handleBackupCreate(w http.ResponseWriter, r *http.Request) {
	target := r.FormValue("target")
	upload := r.FormValue("upload_gdrive") == "1"
	rec, err := s.backup.CreateBackup(target, upload)
	if err != nil {
		redirectMsg(w, r, "/backups", "error", err.Error())
		return
	}
	redirectMsg(w, r, "/backups", "flash", "Backup "+rec.Name+" selesai: "+rec.Message)
}

func (s *Server) handleBackupGDrive(w http.ResponseWriter, r *http.Request) {
	gCfg := backup.GDriveConfig{
		Enabled:            r.FormValue("enabled") == "1",
		AuthMode:           r.FormValue("auth_mode"),
		FolderID:           strings.TrimSpace(r.FormValue("folder_id")),
		ServiceAccountJSON: strings.TrimSpace(r.FormValue("service_account_json")),
		ClientID:           strings.TrimSpace(r.FormValue("client_id")),
		ClientSecret:       strings.TrimSpace(r.FormValue("client_secret")),
		RefreshToken:       strings.TrimSpace(r.FormValue("refresh_token")),
	}
	if err := s.backup.SaveGDriveConfig(gCfg); err != nil {
		redirectMsg(w, r, "/backups", "error", err.Error())
		return
	}
	_ = s.store.SetSetting("backup_schedule", r.FormValue("schedule"))
	if gCfg.Enabled {
		_ = s.store.SetSetting("backup_auto_gdrive", "true")
	} else {
		_ = s.store.SetSetting("backup_auto_gdrive", "false")
	}
	redirectMsg(w, r, "/backups", "flash", "Konfigurasi Google Drive & jadwal backup disimpan.")
}

func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
	rec, err := s.store.GetBackup(id)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", rec.Name))
	http.ServeFile(w, r, rec.FilePath)
}

func (s *Server) handleBackupDelete(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.FormValue("id"), 10, 64)
	if err := s.backup.DeleteBackup(id); err != nil {
		redirectMsg(w, r, "/backups", "error", err.Error())
		return
	}
	redirectMsg(w, r, "/backups", "flash", "Backup berhasil dihapus.")
}

// --- Settings & Audit ---

func (s *Server) handleApps(w http.ResponseWriter, r *http.Request) {
	data := s.baseData(r, "Aplikasi Server", "apps")
	data["Apps"] = s.apps.ListApps()
	s.render(w, "apps.html", data)
}

func (s *Server) apiAppsAction(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AppID  string `json:"app_id"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.apps.StartAction(req.AppID, req.Action); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "app_"+req.Action, req.AppID, "ok", auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) apiAppsStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.apps.GetJobStatus())
}

func (s *Server) apiAppsCheckUpdates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"apps": s.apps.CheckUpdates()})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	data := s.baseData(r, "Pengaturan & Log Audit", "settings")
	logs, _ := s.store.ListAuditLogs(50)
	panelDomain, _ := s.store.GetSetting("panel_domain")
	panelEmail, _ := s.store.GetSetting("panel_email")
	panelSSL, _ := s.store.GetSetting("panel_ssl")
	tz, _ := s.store.GetSetting("timezone")
	if tz == "" {
		tz = system.GetTimezone()
	}
	data["AuditLogs"] = logs
	data["PanelDomain"] = panelDomain
	data["PanelEmail"] = panelEmail
	data["PanelSSL"] = panelSSL == "1"
	data["Timezone"] = tz
	data["ClientMaxBodySize"] = s.tengine.GetClientMaxBodySize()
	data["NowTime"] = time.Now().Format("2006-01-02 15:04:05 MST")
	data["Version"] = s.version
	s.render(w, "settings.html", data)
}

func (s *Server) handleSettingsTimezone(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/settings", http.StatusSeeOther)
		return
	}
	tz := strings.TrimSpace(r.FormValue("timezone"))
	if err := system.SetTimezone(tz); err != nil {
		redirectMsg(w, r, "/settings", "error", err.Error())
		return
	}
	_ = s.store.SetSetting("timezone", tz)
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "timezone", tz, "ok", auth.ClientIP(r))
	redirectMsg(w, r, "/settings", "flash", "Zona waktu berhasil diubah ke "+tz+" ("+time.Now().Format("15:04:05 MST")+").")
}

func (s *Server) handleSettingsClientMaxBodySize(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, "/settings", http.StatusSeeOther)
		return
	}
	val := strings.TrimSpace(r.FormValue("client_max_body_size"))
	if err := s.tengine.SetClientMaxBodySize(val); err != nil {
		redirectMsg(w, r, "/settings", "error", err.Error())
		return
	}
	applied := s.tengine.GetClientMaxBodySize()
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "client_max_body_size", applied, "ok", auth.ClientIP(r))
	redirectMsg(w, r, "/settings", "flash", fmt.Sprintf("Batas ukuran upload (client_max_body_size) berhasil diubah ke %s dan Tengine telah di-reload.", applied))
}

func (s *Server) handlePanelDomain(w http.ResponseWriter, r *http.Request) {
	domain := strings.TrimSpace(strings.ToLower(r.FormValue("panel_domain")))
	email := strings.TrimSpace(r.FormValue("panel_email"))
	sslEnabled := r.FormValue("panel_ssl") == "1"

	if err := s.tengine.ConfigurePanelDomain(domain, email, s.cfg.ListenAddr, sslEnabled); err != nil {
		redirectMsg(w, r, "/settings", "error", err.Error())
		return
	}
	_ = s.store.SetSetting("panel_domain", domain)
	_ = s.store.SetSetting("panel_email", email)
	if sslEnabled {
		_ = s.store.SetSetting("panel_ssl", "1")
	} else {
		_ = s.store.SetSetting("panel_ssl", "0")
	}
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "panel_domain", domain, "ok", auth.ClientIP(r))
	if domain == "" {
		redirectMsg(w, r, "/settings", "flash", "Proxy domain panel dinonaktifkan.")
		return
	}
	scheme := "http"
	if sslEnabled {
		scheme = "https"
	}
	redirectMsg(w, r, "/settings", "flash", fmt.Sprintf("Panel kini dapat diakses melalui %s://%s", scheme, domain))
}

func (s *Server) apiCheckUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := updater.CheckLatest(s.version)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) apiSelfUpdate(w http.ResponseWriter, r *http.Request) {
	info, err := updater.SelfUpdate(s.version)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !info.HasUpdate {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Panel sudah versi terbaru v" + info.CurrentVersion})
		return
	}
	sess := s.auth.GetSession(r)
	s.store.AddAuditLog(sess.Username, "panel_update", "v"+info.LatestVersion, "ok", auth.ClientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Berhasil update ke v" + info.LatestVersion + ". Me-restart service..."})
	go func() {
		time.Sleep(600 * time.Millisecond)
		_, _ = system.RunCommand(10*time.Second, "systemctl", "restart", "tengine-panel")
	}()
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	sess := s.auth.GetSession(r)
	hash, err := auth.HashPassword(r.FormValue("new_password"))
	if err != nil {
		redirectMsg(w, r, "/settings", "error", err.Error())
		return
	}
	if err := s.store.UpdateUserPassword(sess.Username, hash); err != nil {
		redirectMsg(w, r, "/settings", "error", err.Error())
		return
	}
	s.store.AddAuditLog(sess.Username, "change_password", sess.Username, "ok", auth.ClientIP(r))
	redirectMsg(w, r, "/settings", "flash", "Password admin berhasil diperbarui.")
}

// --- JSON APIs ---

func (s *Server) apiStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, system.GetStats())
}

func (s *Server) apiServiceControl(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Service string `json:"service"`
		Action  string `json:"action"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := system.ControlService(req.Service, req.Action); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("Service %s %s berhasil", req.Service, req.Action)})
}

func (s *Server) apiTengineTest(w http.ResponseWriter, r *http.Request) {
	out, err := s.tengine.TestConfig()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error() + " " + out})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Konfigurasi Tengine valid: " + out})
}

func (s *Server) apiFileCreate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var err error
	if req.Type == "dir" {
		err = s.fm.CreateDir(req.Path)
	} else {
		err = s.fm.CreateFile(req.Path)
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) apiFileRename(w http.ResponseWriter, r *http.Request) {
	var req struct {
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fm.Rename(req.OldPath, req.NewPath); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) apiFileDelete(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fm.Delete(req.Path); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) apiFileCompress(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths  []string `json:"paths"`
		Dest   string   `json:"dest"`
		Format string   `json:"format"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fm.Compress(req.Paths, req.Dest, req.Format); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) apiFileExtract(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
		Dest string `json:"dest"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fm.Extract(req.Path, req.Dest); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) apiFileUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(128 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	dir := r.FormValue("dir")
	files := r.MultipartForm.File["files"]
	if len(files) == 0 {
		files = r.MultipartForm.File["file"]
	}
	if len(files) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "tidak ada file yang diunggah"})
		return
	}
	for _, hdr := range files {
		f, err := hdr.Open()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		saveErr := s.fm.SaveUpload(dir, hdr.Filename, f)
		_ = f.Close()
		if saveErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": saveErr.Error()})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": len(files)})
}

func (s *Server) apiFileFixPermissions(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fm.FixPermissions(req.Path); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Permission & kepemilikan www-data berhasil diperbaiki."})
}

func (s *Server) apiFileChmod(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths     []string `json:"paths"`
		Mode      string   `json:"mode"`
		Recursive bool     `json:"recursive"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fm.Chmod(req.Paths, req.Mode, req.Recursive); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Permission berhasil diperbarui ke " + req.Mode})
}

func (s *Server) apiFileMove(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths   []string `json:"paths"`
		DestDir string   `json:"dest_dir"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := s.fm.Move(req.Paths, req.DestDir); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": fmt.Sprintf("%d item berhasil dipindahkan", len(req.Paths))})
}

func (s *Server) apiGDriveTest(w http.ResponseWriter, r *http.Request) {
	gCfg, err := s.backup.LoadGDriveConfig()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	folders, err := backup.TestDriveConnection(gCfg)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": fmt.Sprintf("Koneksi Google Drive sukses! Ditemukan %d folder.", len(folders)),
		"folders": folders,
	})
}

func (s *Server) apiGDriveCreateFolder(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	gCfg, err := s.backup.LoadGDriveConfig()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	folder, err := backup.CreateDriveFolder(gCfg, req.Name)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	gCfg.FolderID = folder.ID
	_ = s.backup.SaveGDriveConfig(gCfg)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"folder":  folder,
		"message": fmt.Sprintf("Folder \"%s\" berhasil dibuat & dipilih!", folder.Name),
	})
}

func (s *Server) apiGDriveDeviceCode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	gCfg, _ := s.backup.LoadGDriveConfig()
	cid, csec := backup.ResolveOAuthClient(req.ClientID, req.ClientSecret)
	if cid == "" {
		cid = gCfg.ClientID
	}
	if csec == "" {
		csec = gCfg.ClientSecret
	}
	dc, err := backup.RequestDeviceCode(cid)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	gCfg.AuthMode = "oauth2"
	gCfg.ClientID = cid
	gCfg.ClientSecret = csec
	_ = s.backup.SaveGDriveConfig(gCfg)
	writeJSON(w, http.StatusOK, dc)
}

func (s *Server) apiGDriveDevicePoll(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
		DeviceCode   string `json:"device_code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	gCfg, _ := s.backup.LoadGDriveConfig()
	cid, csec := backup.ResolveOAuthClient(req.ClientID, req.ClientSecret)
	if cid == "" {
		cid = gCfg.ClientID
	}
	if csec == "" {
		csec = gCfg.ClientSecret
	}
	refreshTok, pending, err := backup.PollDeviceToken(cid, csec, req.DeviceCode)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if pending {
		writeJSON(w, http.StatusOK, map[string]any{"pending": true})
		return
	}
	gCfg.Enabled = true
	gCfg.AuthMode = "oauth2"
	gCfg.ClientID = cid
	gCfg.ClientSecret = csec
	gCfg.RefreshToken = refreshTok
	_ = s.backup.SaveGDriveConfig(gCfg)
	_ = s.store.SetSetting("backup_auto_gdrive", "true")
	writeJSON(w, http.StatusOK, map[string]any{"pending": false, "connected": true, "refresh_token": refreshTok})
}
