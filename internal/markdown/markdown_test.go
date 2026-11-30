package markdown

import "testing"

func TestRender(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "paragraph", in: "Hello world", want: "<p>Hello world</p>\n"},
		{name: "heading", in: "# Title", want: "<h1>Title</h1>\n"},
		{name: "empty", in: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Render(tc.in); got != tc.want {
				t.Errorf("Render(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestExternalLinkExtender(t *testing.T) {
	got := Render("[click](https://example.com)")
	if !contains(got, `target="_blank"`) || !contains(got, `rel="noopener noreferrer"`) {
		t.Errorf("external link missing target/rel attrs: %s", got)
	}
}

func TestInternalLinkUntouched(t *testing.T) {
	got := Render("[home](/workspace/foo)")
	if contains(got, `target="_blank"`) {
		t.Errorf("internal link got target=_blank: %s", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// A destination the browser would execute rather than follow renders as plain
// text. The artifact iframe is same-origin and unsandboxed, so an anchor here
// would run in the dashboard's own origin.
func TestCodeLinksRenderAsText(t *testing.T) {
	for _, in := range []string{
		"[click](javascript:alert(1))",
		"[click](JavaScript:alert(1))",
		"[click](data:text/html,<script>alert(1)</script>)",
		"[click](vbscript:msgbox(1))",
	} {
		got := Render(in)
		if contains(got, "<a ") || contains(got, "href=") {
			t.Errorf("Render(%q) = %q; want no anchor", in, got)
		}
		if !contains(got, "click") {
			t.Errorf("Render(%q) = %q; want the link text kept", in, got)
		}
	}
}

func TestSafeSchemesRenderAsLinks(t *testing.T) {
	for _, in := range []string{"[m](mailto:a@b.c)", "[r](/page/x)", "[h](#row-3)"} {
		if got := Render(in); !contains(got, `<a href=`) {
			t.Errorf("Render(%q) = %q; want an anchor", in, got)
		}
	}
}

// An autolink is the same sink as a link: one allowlist decides both.
func TestAutolinkUsesAllowlist(t *testing.T) {
	for _, in := range []string{"<javascript:alert(1)>", "<tel:+15551234567>", "<blob:https://x/y>"} {
		got := Render(in)
		if contains(got, "<a ") {
			t.Errorf("Render(%q) = %q; want no anchor", in, got)
		}
	}
	for _, in := range []string{"<https://example.com>", "<someone@example.com>"} {
		got := Render(in)
		if !contains(got, `<a href=`) {
			t.Errorf("Render(%q) = %q; want an anchor", in, got)
		}
	}
	if got := Render("<someone@example.com>"); !contains(got, "mailto:someone@example.com") {
		t.Errorf("email autolink lost its mailto href: %q", got)
	}
}
