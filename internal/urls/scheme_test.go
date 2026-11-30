package urls

import "testing"

func TestDashboardPathAcceptsSameOriginPaths(t *testing.T) {
	for _, in := range []string{"/", "/page/x", "/?workspace=alpha", "/page/x#row-3"} {
		got, ok := DashboardPath(in)
		if !ok || got != in {
			t.Errorf("DashboardPath(%q) = %q, %v; want it accepted unchanged", in, got, ok)
		}
	}
}

func TestDashboardPathRejectsOtherOrigins(t *testing.T) {
	cases := map[string]string{
		"javascript scheme":  "javascript:alert(document.cookie)",
		"uppercase scheme":   "JavaScript:alert(1)",
		"tab inside scheme":  "java\tscript:alert(1)",
		"leading space":      " javascript:alert(1)",
		"http origin":        "https://attacker.example/page/x",
		"protocol relative":  "//attacker.example/page/x",
		"backslash relative": `/\attacker.example/page/x`,
		"no leading slash":   "page/x",
		"fragment only":      "#row-3",
		"empty":              "",
		"data uri":           "data:text/html,<script>alert(1)</script>",
	}
	for name, in := range cases {
		if got, ok := DashboardPath(in); ok {
			t.Errorf("%s: DashboardPath(%q) = %q, true; want refused", name, in, got)
		}
	}
}

func TestLinkHrefAcceptsAddresses(t *testing.T) {
	for _, in := range []string{
		"https://example.com/a",
		"http://example.com",
		"mailto:someone@example.com",
		"/page/x",
		"#row-3",
		"assets/app.css",
		"../other.md",
		"//example.com/a", // protocol-relative: an address, still http(s)
	} {
		got, ok := LinkHref(in)
		if !ok || got != in {
			t.Errorf("LinkHref(%q) = %q, %v; want it accepted unchanged", in, got, ok)
		}
	}
}

func TestLinkHrefRejectsCode(t *testing.T) {
	cases := map[string]string{
		"javascript scheme": "javascript:alert(1)",
		"mixed case scheme": "JaVaScRiPt:alert(1)",
		"tab inside scheme": "java\tscript:alert(1)",
		"newline in scheme": "java\nscript:alert(1)",
		"leading space":     "  javascript:alert(1)",
		"data uri":          "data:text/html,<script>alert(1)</script>",
		"vbscript":          "vbscript:msgbox(1)",
		"file":              "file:///etc/passwd",
		"unknown scheme":    "harbor:open",
		"empty":             "",
		"whitespace only":   "   ",
	}
	for name, in := range cases {
		if got, ok := LinkHref(in); ok {
			t.Errorf("%s: LinkHref(%q) = %q, true; want refused", name, in, got)
		}
	}
}

// A colon in the path is not a scheme once a slash comes first.
func TestLinkHrefColonInPath(t *testing.T) {
	in := "/page/notes: draft"
	if got, ok := LinkHref(in); !ok || got != in {
		t.Fatalf("LinkHref(%q) = %q, %v; want it accepted", in, got, ok)
	}
}
