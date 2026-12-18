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
}
