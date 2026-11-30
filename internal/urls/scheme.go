package urls

import "strings"

// Every URL Harbor hands to a browser — a link inside an artifact, a
// "navigate" event pushed to an open tab — must be an address the browser
// follows, never code it runs. One allowlist answers that for both call sites;
// the two policies differ only in whether leaving the dashboard is allowed.
//
//	DashboardPath  the tab is Harbor's, so the target is a path on Harbor
//	LinkHref       an artifact may reach anything http(s)/mailto reaches, plus
//	               relative paths inside its own workspace
//
// Everything else (javascript:, data:, vbscript:, file:, an unknown scheme)
// is refused. The caller decides what a refusal means: the markdown renderer
// drops the anchor, the notify handler returns 400.

// allowedSchemes is the one allowlist. A reference with no scheme at all is
// relative and needs no entry.
var allowedSchemes = map[string]bool{
	"http":   true,
	"https":  true,
	"mailto": true,
}

// DashboardPath returns raw as a same-origin path on the dashboard, or false
// when it points anywhere else. This is the only shape a "navigate" event may
// carry: the event moves a tab the user already has open on Harbor, so a
// destination that leaves the origin is either a mistake or an attack.
func DashboardPath(raw string) (string, bool) {
	s := cleanURL(raw)
	if _, _, hasScheme := schemeOf(s); hasScheme {
		return "", false
	}
	// Exactly one leading slash. Browsers read "//host" as another origin,
	// and normalize the backslash in "/\host" to the same thing.
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.HasPrefix(s, `/\`) {
		return "", false
	}
	return s, true
}

// LinkHref returns the destination a markdown link may use, or false when the
// browser would run it instead of following it. Relative references, fragments,
// and the allowlisted schemes pass; the original text comes back cleaned of the
// control characters browsers strip before parsing.
func LinkHref(dst string) (string, bool) {
	s := cleanURL(dst)
	if s == "" {
		return "", false
	}
	if scheme, _, hasScheme := schemeOf(s); hasScheme && !allowedSchemes[scheme] {
		return "", false
	}
	return s, true
}

// schemeOf splits a URL into its scheme and the rest. hasScheme is false for a
// relative reference: per RFC 3986 the scheme ends at the first colon, and a
// colon that follows a slash, question mark, or fragment marker is part of the
// path instead.
func schemeOf(s string) (scheme, rest string, hasScheme bool) {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ':':
			if !validScheme(s[:i]) {
				return "", s, false
			}
			return strings.ToLower(s[:i]), s[i+1:], true
		case '/', '?', '#':
			return "", s, false
		}
	}
	return "", s, false
}

// validScheme reports whether s is an RFC 3986 scheme: a letter, then letters,
// digits, "+", "-", or ".".
func validScheme(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		case i > 0 && (c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'):
		default:
			return false
		}
	}
	return true
}

// cleanURL removes the characters a browser strips before it parses a URL, so
// "java\tscript:" is judged as the javascript: it becomes. Interior spaces stay
// — they are legal in a path and the browser percent-encodes them.
func cleanURL(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		if c := raw[i]; c >= 0x20 && c != 0x7f {
			b.WriteByte(c)
		}
	}
	return strings.Trim(b.String(), " ")
}
