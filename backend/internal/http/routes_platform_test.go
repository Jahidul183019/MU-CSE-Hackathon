package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestPlatformSLOAndDeadMan(t *testing.T) {
	alive := func(d *Deps) {
		d.Platform.Heartbeat = func(context.Context) (time.Duration, bool, error) { return 3 * time.Second, true, nil }
	}
	h := newHarness(t, alive)
	for i := 0; i < 5; i++ {
		h.do(http.MethodGet, "/api/incidents", "sre-demo", "", "")
	}
	r := h.do(http.MethodGet, "/api/platform/slo", "", "", "")
	rep, _ := r.body["report"].(map[string]any)
	if r.status != http.StatusOK || rep == nil {
		t.Fatalf("platform slo: %d %v", r.status, r.body)
	}
	av, _ := rep["availability"].(map[string]any)
	if av["total"].(float64) < 5 || av["met"] != true {
		t.Fatalf("own availability must count real API traffic: %v", av)
	}
	if dm, _ := rep["dead_mans_switch"].(map[string]any); dm["firing"] != false {
		t.Fatalf("a fresh heartbeat must not fire: %v", dm)
	}
	if raw := scrape(t, h.srv.URL); !strings.Contains(raw, `chabagan_deadman_firing{instance_id="test"} 0`) {
		t.Fatalf("an alive worker reads 0:\n%s", grepLines(raw, "deadman"))
	}

	silent := newHarness(t, func(d *Deps) {
		d.Platform.Heartbeat = func(context.Context) (time.Duration, bool, error) { return 0, false, errors.New("no rows") }
	})
	// A scrape alone (no /platform/slo call first) must already see the switch firing.
	// Match the gauge line, not the HELP text, which also contains "1 while ...".
	if raw := scrape(t, silent.srv.URL); !strings.Contains(raw, `chabagan_deadman_firing{instance_id="test"} 1`) {
		t.Fatalf("a scrape must refresh the dead-man gauge first:\n%s", grepLines(raw, "deadman"))
	}
	r = silent.do(http.MethodGet, "/api/platform/slo", "", "", "")
	rep, _ = r.body["report"].(map[string]any)
	if dm, _ := rep["dead_mans_switch"].(map[string]any); dm["firing"] != true || rep["healthy"] != false {
		t.Fatalf("a silent worker must fire the switch: %v", rep)
	}
}

func scrape(t *testing.T, base string) string {
	t.Helper()
	res, err := http.Get(base + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return string(raw)
}

func grepLines(s, sub string) string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, sub) {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}
