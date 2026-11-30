package server

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// guard refuses every request that did not come from the dashboard's own
// origin. Two attacks land on this seam:
//
//   - DNS rebinding. An attacker page keeps its own hostname and re-resolves it
//     to 127.0.0.1, so the browser sends dashboard requests with a foreign Host
//     and reads the responses. Requiring a loopback Host kills it.
//   - Cross-site writes. A page on another origin posts to the dashboard's port;
//     the browser names that origin in Origin (and Sec-Fetch-Site). Requiring a
//     loopback Origin kills it.
//
// Both are properties of the request, not of the route, so the whole mux sits
// behind one wrapper and a route added later is covered without touching this
// file. Non-browser callers (the CLI) send neither header and pass on the Host
// check alone.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			http.Error(w, "Harbor answers only on localhost; that Host is not loopback", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(r.Host, origin) {
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		// The header covers what Origin misses: a request the browser sends
		// without an Origin still names the site that started it. Opening a page
		// from a link in another app is the one cross-site case that is allowed.
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
			if !opensPage(r) {
				http.Error(w, "cross-site request refused", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// opensPage reports whether the browser is opening a document rather than
// asking for its content: a Harbor link pasted into Slack, Teams, or a mail
// client is a cross-site top-level navigation. Letting it through exposes
// nothing — the initiating app cannot read the response, and the Host check
// already rules out the rebinding read. The exemption is GET/HEAD only, so a
// cross-site form POST stays refused.
func opensPage(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	return r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document"
}

// loopbackHost reports whether a Host header names this machine's loopback
// interface. The port is ignored: the dashboard binds one port and the browser
// echoes it back, but the question here is who, not which.
func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sameOrigin reports whether an Origin header names the origin the request was
// sent to. Another loopback port is still another site — that is where a local
// dev server, a docs preview, or a hostile npm postinstall page runs. A browser
// only ever serializes `scheme "://" host [":" port]` here, so anything else
// (userinfo, a path, a fragment, a non-http scheme) is not an origin.
func sameOrigin(host, origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return false // "null" (the opaque origin) parses to no host
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return strings.EqualFold(u.Host, host)
}
