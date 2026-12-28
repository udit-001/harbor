// Package folders owns folder path identity: two spellings that name the same
// directory compare equal under the platform's filesystem rules.
package folders

import (
	"path/filepath"
	"runtime"
	"strings"
)

// CaseInsensitive reports whether folder paths ignore letter case. Windows and
// default macOS volumes are case-insensitive. Tests may override it to exercise
// another platform's filesystem rule.
var CaseInsensitive = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// Same reports whether a and b name the same folder. The comparison is
// lexical: paths are made absolute and cleaned, then case-folded on a
// case-insensitive platform. Symlinks are not resolved.
func Same(a, b string) bool {
	ka, kb := key(a), key(b)
	return ka != "" && ka == kb
}

// Contains reports whether dir is root or a descendant of it. Paths compare
// by folder identity, so a letter-case difference does not break containment
// on a case-insensitive platform.
func Contains(dir, root string) bool {
	d, r := key(dir), key(root)
	if d == "" || r == "" {
		return false
	}
	if d == r {
		return true
	}
	sep := string(filepath.Separator)
	if strings.HasSuffix(r, sep) {
		return strings.HasPrefix(d, r)
	}
	return strings.HasPrefix(d, r+sep)
}

func key(folder string) string {
	if folder == "" {
		return ""
	}
	abs, err := filepath.Abs(folder)
	if err != nil {
		return ""
	}
	cleaned := filepath.Clean(abs)
	if CaseInsensitive {
		return strings.ToLower(cleaned)
	}
	return cleaned
}
