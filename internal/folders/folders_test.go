package folders

import (
	"path/filepath"
	"runtime"
	"testing"
)

func withCaseInsensitive(t *testing.T, on bool) {
	t.Helper()
	orig := CaseInsensitive
	CaseInsensitive = on
	t.Cleanup(func() { CaseInsensitive = orig })
}

func TestCaseInsensitiveDefaultMatchesPlatform(t *testing.T) {
	want := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if CaseInsensitive != want {
		t.Fatalf("CaseInsensitive = %v on %s, want %v", CaseInsensitive, runtime.GOOS, want)
	}
}

func TestSameUsesPathIdentity(t *testing.T) {
	base := t.TempDir()
	upper := filepath.Join(base, "Project")
	lower := filepath.Join(base, "project")
	trailing := upper + string(filepath.Separator)

	withCaseInsensitive(t, true)
	if !Same(upper, lower) {
		t.Fatal("case variants did not match as the same folder")
	}
	if !Same(upper, trailing) {
		t.Fatal("a trailing separator changed the folder identity")
	}
	if Same(upper, filepath.Join(base, "Other")) {
		t.Fatal("different folders matched")
	}
	if Same("", "") {
		t.Fatal("empty path matched itself")
	}

	withCaseInsensitive(t, false)
	if Same(upper, lower) {
		t.Fatal("case variants matched on a case-sensitive platform")
	}
}

func TestContainsUsesPathIdentity(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "Project")

	withCaseInsensitive(t, true)
	for _, tc := range []struct {
		name string
		dir  string
		want bool
	}{
		{"root itself", root, true},
		{"descendant with different case", filepath.Join(base, "project", "Sub"), true},
		{"sibling sharing a prefix", filepath.Join(base, "Project2"), false},
		{"parent", base, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Contains(tc.dir, root); got != tc.want {
				t.Errorf("Contains(%q, %q) = %v, want %v", tc.dir, root, got, tc.want)
			}
		})
	}
}
