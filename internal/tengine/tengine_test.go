package tengine

import (
	"strings"
	"testing"

	"github.com/agus-salim/tengine-panel/internal/config"
	"github.com/agus-salim/tengine-panel/internal/store"
)

func TestValidateDomain(t *testing.T) {
	valid := []string{"example.com", "sub.example.co.id", "app-1.test.org"}
	for _, d := range valid {
		if err := ValidateDomain(d); err != nil {
			t.Errorf("expected valid domain %q, got %v", d, err)
		}
	}
	invalid := []string{"", "localhost", "bad;rm -rf /", "../etc", "foo bar.com"}
	for _, d := range invalid {
		if err := ValidateDomain(d); err == nil {
			t.Errorf("expected invalid domain %q to fail", d)
		}
	}
}

func TestRenderVHostSSLRedirect(t *testing.T) {
	m := NewManager(config.DefaultConfig(), nil)
	out := m.RenderVHost(&store.Site{
		Domain:      "app.example.com",
		RootPath:    "/var/www/app.example.com/public",
		SiteType:    "php",
		PHPVersion:  "8.3",
		SSLEnabled:  true,
		ForceHTTPS:  true,
		RewriteMode: "laravel",
		Enabled:     true,
	})
	if !strings.Contains(out, "return 301 https://$host$request_uri;") {
		t.Fatal("expected HTTPS redirect block")
	}
	if !strings.Contains(out, "fastcgi_pass unix:/run/php/php8.3-fpm.sock;") {
		t.Fatal("expected PHP 8.3 FPM socket")
	}
	if !strings.Contains(out, "client_max_body_size 128M;") {
		t.Fatal("expected default client_max_body_size 128M")
	}
	if !strings.Contains(out, "location ^~ /.well-known/acme-challenge/") {
		t.Fatal("expected acme-challenge location in ForceHTTPS redirect block")
	}
}

func TestRenderVHostProxyACME(t *testing.T) {
	m := NewManager(config.DefaultConfig(), nil)
	out := m.RenderVHost(&store.Site{
		Domain:    "cloud.example.com",
		RootPath:  "/var/www/cloud.example.com/public",
		SiteType:  "proxy",
		ProxyPass: "http://127.0.0.1:8086",
		Enabled:   true,
	})
	if !strings.Contains(out, "location ^~ /.well-known/acme-challenge/") {
		t.Fatal("expected acme-challenge location on proxy site")
	}
	if !strings.Contains(out, "proxy_pass http://127.0.0.1:8086;") {
		t.Fatal("expected proxy_pass directive")
	}
}

func TestValidateClientMaxBodySize(t *testing.T) {
	valid := map[string]string{
		"128m": "128M",
		"512M": "512M",
		"1g":   "1G",
		"10G":  "10G",
		"0":    "0",
		"1024": "1024",
	}
	for in, want := range valid {
		got, err := ValidateClientMaxBodySize(in)
		if err != nil {
			t.Errorf("expected valid %q, got err %v", in, err)
		} else if got != want {
			t.Errorf("ValidateClientMaxBodySize(%q) = %q, want %q", in, got, want)
		}
	}
	invalid := []string{"", "-10M", "abc", "128MB", "10G; rm -rf /"}
	for _, in := range invalid {
		if _, err := ValidateClientMaxBodySize(in); err == nil {
			t.Errorf("expected invalid %q to fail", in)
		}
	}
}
