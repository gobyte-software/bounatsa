package demo

import (
	"context"
	"testing"
	"time"

	"github.com/gobyte-software/bounatsa/internal/checks"
	"github.com/gobyte-software/bounatsa/internal/ip"
	"github.com/gobyte-software/bounatsa/internal/status"
)

func TestScriptUnfolds(t *testing.T) {
	ctx := context.Background()
	w := New()
	cfg := Config()
	for _, c := range cfg.Checks {
		if err := checks.Validate(c); err != nil {
			t.Errorf("demo check %q is not valid: %v", c.Name, err)
		}
	}

	before, _ := w.Public(ctx, ip.V4)
	page, _ := w.Adapter("statuspage")
	calm, _ := page.Fetch(ctx, cfg.Providers[1].URL)
	if calm.Level != status.Up {
		t.Errorf("the demo should start calm, got %v", calm.Level)
	}

	w.start = time.Now().Add(-outageAt - time.Second)
	after, _ := w.Public(ctx, ip.V4)
	if before == after {
		t.Error("the address should have changed")
	}
	rough, _ := page.Fetch(ctx, cfg.Providers[1].URL)
	if rough.Level != status.Degraded || len(rough.Incidents) != 1 {
		t.Errorf("Cloudflare should have an incident, got %v with %d", rough.Level, len(rough.Incidents))
	}
	if other, _ := page.Fetch(ctx, cfg.Providers[0].URL); other.Level != status.Up {
		t.Error("GitHub should stay up")
	}
	if res := w.Check(ctx, cfg.Checks[2]); res.Level != status.Down {
		t.Errorf("the database should be down, got %v", res.Level)
	}
	if res := w.Check(ctx, cfg.Checks[0]); res.Level != status.Up {
		t.Errorf("the website should be up, got %v", res.Level)
	}
}
