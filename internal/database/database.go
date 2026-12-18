package database

import (
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/agus-salim/tengine-panel/internal/system"
)

var safeIdentRe = regexp.MustCompile(`^[a-zA-Z0-9_]{1,63}$`)

type EngineStatus struct {
	Engine    string   `json:"engine"` // mariadb | postgresql
	Installed bool     `json:"installed"`
	Active    bool     `json:"active"`
	Host      string   `json:"host"`
	Port      int      `json:"port"`
	Databases []string `json:"databases"`
	Users     []string `json:"users"`
}

func ValidateIdent(name string) error {
	if !safeIdentRe.MatchString(name) {
		return fmt.Errorf("nama tidak valid (hanya huruf, angka, underscore, maks 63 karakter): %q", name)
	}
	return nil
}

func ValidatePassword(pw string) error {
	if len(pw) < 8 || strings.ContainsAny(pw, "'\"\\;\n\r") {
		return errors.New("password minimal 8 karakter dan tidak boleh mengandung kutip/backslash/titik koma")
	}
	return nil
}

// GetMariaDBStatus inspects MariaDB/MySQL service, databases, and users.
func GetMariaDBStatus() EngineStatus {
	st := EngineStatus{
		Engine: "mariadb",
		Host:   "127.0.0.1",
		Port:   3306,
	}
	if _, err := exec.LookPath("mariadb"); err == nil {
		st.Installed = true
	} else if _, err := exec.LookPath("mysql"); err == nil {
		st.Installed = true
	}
	if !st.Installed {
		return st
	}
	if system.CheckService("mariadb").Active || system.CheckService("mysql").Active {
		st.Active = true
	}
	if st.Active {
		if out, err := runMariaDB("SHOW DATABASES;"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if line == "" || line == "Database" || line == "information_schema" || line == "performance_schema" || line == "mysql" || line == "sys" {
					continue
				}
				st.Databases = append(st.Databases, line)
			}
		}
		if out, err := runMariaDB("SELECT DISTINCT CONCAT(User, '@', Host) FROM mysql.user WHERE User != '';"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if line != "" && !strings.HasPrefix(line, "CONCAT") {
					st.Users = append(st.Users, line)
				}
			}
		}
	}
	return st
}

// GetPostgresStatus inspects PostgreSQL service, databases, and roles.
func GetPostgresStatus() EngineStatus {
	st := EngineStatus{
		Engine: "postgresql",
		Host:   "127.0.0.1",
		Port:   5432,
	}
	if _, err := exec.LookPath("psql"); err == nil {
		st.Installed = true
	}
	if !st.Installed {
		return st
	}
	st.Active = system.CheckService("postgresql").Active
	if st.Active {
		if out, err := runPostgres("SELECT datname FROM pg_database WHERE datistemplate = false ORDER BY datname;"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if line != "" {
					st.Databases = append(st.Databases, line)
				}
			}
		}
		if out, err := runPostgres("SELECT rolname FROM pg_roles WHERE rolcanlogin = true ORDER BY rolname;"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				line = strings.TrimSpace(line)
				if line != "" {
					st.Users = append(st.Users, line)
				}
			}
		}
	}
	return st
}

// CreateDatabase creates a database, optional user, and grants full privileges on that database.
func CreateDatabase(engine, dbName, dbUser, dbPass string) error {
	if err := ValidateIdent(dbName); err != nil {
		return err
	}
	if dbUser != "" {
		if err := ValidateIdent(dbUser); err != nil {
			return err
		}
		if err := ValidatePassword(dbPass); err != nil {
			return err
		}
	}

	switch engine {
	case "mariadb":
		sql := fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;", dbName)
		if dbUser != "" {
			sql += fmt.Sprintf(" CREATE USER IF NOT EXISTS '%s'@'localhost' IDENTIFIED BY '%s';", dbUser, dbPass)
			sql += fmt.Sprintf(" CREATE USER IF NOT EXISTS '%s'@'127.0.0.1' IDENTIFIED BY '%s';", dbUser, dbPass)
			sql += fmt.Sprintf(" GRANT ALL PRIVILEGES ON `%s`.* TO '%s'@'localhost';", dbName, dbUser)
			sql += fmt.Sprintf(" GRANT ALL PRIVILEGES ON `%s`.* TO '%s'@'127.0.0.1'; FLUSH PRIVILEGES;", dbName, dbUser)
		}
		_, err := runMariaDB(sql)
		return err

	case "postgresql":
		if dbUser != "" {
			roleSQL := fmt.Sprintf("DO $$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '%s') THEN CREATE ROLE \"%s\" WITH LOGIN PASSWORD '%s'; END IF; END $$;", dbUser, dbUser, dbPass)
			if _, err := runPostgres(roleSQL); err != nil {
				return err
			}
			if _, err := runPostgres(fmt.Sprintf("CREATE DATABASE \"%s\" OWNER \"%s\";", dbName, dbUser)); err != nil {
				return err
			}
			_, err := runPostgres(fmt.Sprintf("GRANT ALL PRIVILEGES ON DATABASE \"%s\" TO \"%s\";", dbName, dbUser))
			return err
		}
		_, err := runPostgres(fmt.Sprintf("CREATE DATABASE \"%s\";", dbName))
		return err

	default:
		return errors.New("engine database tidak didukung")
	}
}

// DeleteDatabase drops a database (preventing deletion of system databases).
func DeleteDatabase(engine, dbName string) error {
	if err := ValidateIdent(dbName); err != nil {
		return err
	}
	protected := map[string]bool{
		"mysql": true, "information_schema": true, "performance_schema": true,
		"sys": true, "postgres": true, "template0": true, "template1": true,
	}
	if protected[strings.ToLower(dbName)] {
		return errors.New("database sistem tidak boleh dihapus")
	}

	switch engine {
	case "mariadb":
		_, err := runMariaDB(fmt.Sprintf("DROP DATABASE IF EXISTS `%s`;", dbName))
		return err
	case "postgresql":
		_, err := runPostgres(fmt.Sprintf("DROP DATABASE IF EXISTS \"%s\";", dbName))
		return err
	default:
		return errors.New("engine database tidak didukung")
	}
}

// DeleteUser drops a database user/role.
func DeleteUser(engine, username string) error {
	// strip @host if passed from MariaDB display
	if idx := strings.Index(username, "@"); idx != -1 {
		host := username[idx+1:]
		user := username[:idx]
		if err := ValidateIdent(user); err != nil {
			return err
		}
		if user == "root" || user == "mariadb.sys" {
			return errors.New("user sistem tidak boleh dihapus")
		}
		if engine == "mariadb" {
			_, err := runMariaDB(fmt.Sprintf("DROP USER IF EXISTS '%s'@'%s'; FLUSH PRIVILEGES;", user, host))
			return err
		}
	}
	if err := ValidateIdent(username); err != nil {
		return err
	}
	if username == "root" || username == "postgres" {
		return errors.New("user sistem tidak boleh dihapus")
	}
	switch engine {
	case "mariadb":
		_, err := runMariaDB(fmt.Sprintf("DROP USER IF EXISTS '%s'@'localhost'; DROP USER IF EXISTS '%s'@'127.0.0.1'; FLUSH PRIVILEGES;", username, username))
		return err
	case "postgresql":
		_, err := runPostgres(fmt.Sprintf("DROP ROLE IF EXISTS \"%s\";", username))
		return err
	default:
		return errors.New("engine database tidak didukung")
	}
}

// UpdateUserPassword changes the password for an existing MariaDB or PostgreSQL user.
func UpdateUserPassword(engine, username, newPass string) error {
	if err := ValidatePassword(newPass); err != nil {
		return err
	}
	if idx := strings.Index(username, "@"); idx != -1 {
		host := username[idx+1:]
		user := username[:idx]
		if err := ValidateIdent(user); err != nil {
			return err
		}
		if engine == "mariadb" {
			_, err := runMariaDB(fmt.Sprintf("ALTER USER '%s'@'%s' IDENTIFIED BY '%s'; FLUSH PRIVILEGES;", user, host, newPass))
			return err
		}
	}
	if err := ValidateIdent(username); err != nil {
		return err
	}
	switch engine {
	case "mariadb":
		_, err := runMariaDB(fmt.Sprintf("ALTER USER '%s'@'localhost' IDENTIFIED BY '%s'; ALTER USER '%s'@'127.0.0.1' IDENTIFIED BY '%s'; FLUSH PRIVILEGES;", username, newPass, username, newPass))
		return err
	case "postgresql":
		_, err := runPostgres(fmt.Sprintf("ALTER ROLE \"%s\" WITH PASSWORD '%s';", username, newPass))
		return err
	default:
		return errors.New("engine database tidak didukung")
	}
}

func runMariaDB(query string) (string, error) {
	bin := "mariadb"
	if _, err := exec.LookPath(bin); err != nil {
		bin = "mysql"
	}
	return system.RunCommand(10*time.Second, bin, "-N", "-e", query)
}

func runPostgres(query string) (string, error) {
	return system.RunCommand(10*time.Second, "su", "-", "postgres", "-c", fmt.Sprintf("psql -t -A -c %q", query))
}
