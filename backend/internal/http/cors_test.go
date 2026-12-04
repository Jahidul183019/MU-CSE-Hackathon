package httpapi

import (
	"net/http"
	"reflect"
	"testing"
)

const vercelOrigin = "https://cha-bagan-ops-ai-teal.vercel.app"

func withCORS(d *Deps) { d.CORSOrigins = []string{vercelOrigin} }

type corsResp struct {
	StatusCode int
	Header     http.Header
}

func corsReq(t *testing.T, h *harness, method, path, origin string, hdr map[string]string) corsResp {
	t.Helper()
	req, _ := http.NewRequest(method, h.srv.URL+path, nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return corsResp{StatusCode: res.StatusCode, Header: res.Header}
}

func TestParseOrigins(t *testing.T) {
	got := ParseOrigins(" https://a.app/ ,, https://b.app")
	if want := []string{"https://a.app", "https://b.app"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if ParseOrigins("") != nil {
		t.Fatal("empty input must give no origins")
	}
}

func TestCORSAllowedOriginGetsHeaders(t *testing.T) {
	h := newHarness(t, withCORS)
	res := corsReq(t, h, http.MethodGet, "/api/healthz", vercelOrigin, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d", res.StatusCode)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != vercelOrigin {
		t.Fatalf("allow-origin %q", got)
	}
	if res.Header.Get("Access-Control-Expose-Headers") == "" {
		t.Fatal("X-Instance must be exposed to the UI")
	}
}

func TestCORSPreflightSkipsAuth(t *testing.T) {
	h := newHarness(t, withCORS)
	res := corsReq(t, h, http.MethodOptions, "/api/incidents", vercelOrigin, map[string]string{
		"Access-Control-Request-Method":  "POST",
		"Access-Control-Request-Headers": "authorization, content-type, idempotency-key",
	})
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("preflight status %d, want 204", res.StatusCode)
	}
	if res.Header.Get("Access-Control-Allow-Headers") == "" || res.Header.Get("Access-Control-Allow-Methods") == "" {
		t.Fatal("preflight must list allowed methods and headers")
	}
}

func TestCORSOtherOriginGetsNothing(t *testing.T) {
	h := newHarness(t, withCORS)
	res := corsReq(t, h, http.MethodGet, "/api/healthz", "https://evil.example", nil)
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("unlisted origin got allow-origin %q", got)
	}
	// Off by default: no allowlist means no CORS headers for anyone.
	h2 := newHarness(t)
	res2 := corsReq(t, h2, http.MethodGet, "/api/healthz", vercelOrigin, nil)
	if got := res2.Header.Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("CORS must be off without an allowlist, got %q", got)
	}
}
