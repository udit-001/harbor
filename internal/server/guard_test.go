package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The guard is a property of the request, not of the route: every case below
// drives the whole mux, and every route answers the same way.

// DNS rebinding: an attacker page keeps its own hostname and re-resolves it to
// 127.0.0.1, so the browser sends the dashboard's requests with a foreign Host
// and can read the responses. A loopback Host requirement kills it.
func TestGuardRejectsForeignHost(t *testing.T) {
	env := newTestEnv(t)
	for _, host := range []string{
		"attacker.example",
		"attacker.example:7788",
		"127.0.0.1.attacker.example:7788",
		"0.0.0.0:7788",
		"",
	} {
		req := httptest.NewRequest("GET", "/api/pages", nil)
		req.Host = host
		if code := env.serve(req).Code; code != http.StatusForbidden {
			t.Errorf("Host %q: got %d, want 403", host, code)
		}
	}
}

func TestGuardAcceptsLoopbackHost(t *testing.T) {
	env := newTestEnv(t)
	for _, host := range []string{
		"127.0.0.1:7788",
		"127.0.0.1",
		"localhost:7788",
		"LOCALHOST:7788",
		"localhost.",
		"[::1]:7788",
		"::1",
		"127.9.9.9:7788",
	} {
		req := httptest.NewRequest("GET", "/api/pages", nil)
		req.Host = host
		if code := env.serve(req).Code; code != http.StatusOK {
			t.Errorf("Host %q: got %d, want 200", host, code)
		}
	}
}

// A cross-site POST carries the attacker's Origin. Without this check a page on
// the open internet can post a comment, edit one, or broadcast a navigate event.
func TestGuardRejectsCrossSiteOrigin(t *testing.T) {
	env := newTestEnv(t)
	for _, origin := range []string{
		"https://attacker.example",
		"http://attacker.example:7788",
		"http://localhost:3000", // another local origin is still another origin
		"null",                  // sandboxed iframe / file:// send this
	} {
		req := httptest.NewRequest("POST", "/api/notify", strings.NewReader(`{"topic":"home","type":"changed"}`))
		req.Host = "127.0.0.1:7788"
		req.Header.Set("Origin", origin)
		if code := env.serve(req).Code; code != http.StatusForbidden {
			t.Errorf("Origin %q: got %d, want 403", origin, code)
		}
	}
}

func TestGuardAcceptsOwnOrigin(t *testing.T) {
	env := newTestEnv(t)
	cases := []struct{ host, origin string }{
		{"127.0.0.1:7788", ""}, // the CLI sends no Origin
		{"127.0.0.1:7788", "http://127.0.0.1:7788"},
		{"localhost:7788", "http://localhost:7788"},
		{"[::1]:7788", "http://[::1]:7788"},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("POST", "/api/notify", strings.NewReader(`{"topic":"home","type":"changed"}`))
		req.Host = tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if code := env.serve(req).Code; code != http.StatusOK {
			t.Errorf("Host %q Origin %q: got %d, want 200", tc.host, tc.origin, code)
		}
	}
}

// Sec-Fetch-Site covers what Origin misses: a request with no Origin header
// still names the site that started it.
func TestGuardRejectsCrossSiteFetch(t *testing.T) {
	env := newTestEnv(t)
	for _, site := range []string{"cross-site", "same-site"} {
		req := httptest.NewRequest("POST", "/api/notify", strings.NewReader(`{"topic":"home","type":"changed"}`))
		req.Host = "127.0.0.1:7788"
		req.Header.Set("Sec-Fetch-Site", site)
		if code := env.serve(req).Code; code != http.StatusForbidden {
			t.Errorf("Sec-Fetch-Site %q: got %d, want 403", site, code)
		}
	}
	for _, site := range []string{"", "same-origin", "none"} {
		req := httptest.NewRequest("POST", "/api/notify", strings.NewReader(`{"topic":"home","type":"changed"}`))
		req.Host = "127.0.0.1:7788"
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		if code := env.serve(req).Code; code != http.StatusOK {
			t.Errorf("Sec-Fetch-Site %q: got %d, want 200", site, code)
		}
	}
}

// The wrapper sits outside the route table, so a route added later is guarded
// without touching this file. /api/notify is GET-405 here: a 403 proves the
// guard ran before the mux.
func TestGuardCoversEveryRoute(t *testing.T) {
	env := newTestEnv(t)
	for _, target := range []string{"/", "/about", "/api/pages", "/css/app.css", "/page/x", "/api/notify"} {
		req := httptest.NewRequest("GET", target, nil)
		req.Host = "attacker.example"
		if code := env.serve(req).Code; code != http.StatusForbidden {
			t.Errorf("%s: got %d, want 403", target, code)
		}
	}
}

// A browser serializes Origin as scheme://host:port and nothing else, so a
// value carrying userinfo, a path, or a fragment is not an origin at all.
func TestGuardRejectsMalformedOrigin(t *testing.T) {
	env := newTestEnv(t)
	for _, origin := range []string{
		"http://evil.com@127.0.0.1:7788",
		"//127.0.0.1:7788",
		"http://127.0.0.1:7788/",
		"http://127.0.0.1:7788#x",
		"ftp://127.0.0.1:7788",
		"127.0.0.1:7788",
	} {
		req := httptest.NewRequest("POST", "/api/notify", strings.NewReader(`{"topic":"home","type":"changed"}`))
		req.Host = "127.0.0.1:7788"
		req.Header.Set("Origin", origin)
		if code := env.serve(req).Code; code != http.StatusForbidden {
			t.Errorf("Origin %q: got %d, want 403", origin, code)
		}
	}
}

// A link to Harbor pasted into Slack, Teams, or a mail client is a cross-site
// top-level navigation: the browser reports Sec-Fetch-Site: cross-site. It is
// still just a page load — the initiating app cannot read the response, and the
// Host check already rules out the rebinding read — so it opens.
func TestGuardOpensCrossSitePageLoad(t *testing.T) {
	env := newTestEnv(t)
	slug := seedCommentPage(t, env)
	req := httptest.NewRequest("GET", "/page/"+slug, nil)
	req.Host = "127.0.0.1:7788"
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	req.Header.Set("Sec-Fetch-Dest", "document")
	if code := env.serve(req).Code; code != http.StatusOK {
		t.Fatalf("cross-site page load: got %d, want 200", code)
	}
}

// The page-load exemption is for GET/HEAD navigations a browser opens as a
// document. Everything else stays refused: a form POST, an XHR, a subresource,
// an iframe.
func TestGuardExemptionDoesNotCoverRequests(t *testing.T) {
	env := newTestEnv(t)
	slug := seedCommentPage(t, env)
	cases := []struct {
		name, method, target, mode, dest string
	}{
		{"form post", "POST", "/api/pages/" + slug + "/comments", "navigate", "document"},
		{"fetch", "GET", "/api/pages", "cors", "empty"},
		{"script", "GET", "/css/app.css", "no-cors", "script"},
		{"iframe", "GET", "/page/" + slug, "navigate", "iframe"},
		{"no mode or dest", "GET", "/page/" + slug, "", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.target, strings.NewReader(`{"body":"x"}`))
		req.Host = "127.0.0.1:7788"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		if tc.mode != "" {
			req.Header.Set("Sec-Fetch-Mode", tc.mode)
		}
		if tc.dest != "" {
			req.Header.Set("Sec-Fetch-Dest", tc.dest)
		}
		if code := env.serve(req).Code; code != http.StatusForbidden {
			t.Errorf("%s: got %d, want 403", tc.name, code)
		}
	}
}
