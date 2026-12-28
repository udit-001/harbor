package db

import (
	"errors"
	"strings"
	"testing"
)

func TestNotFoundErrorsAreClean(t *testing.T) {
	s := newTestStore(t)
	wsID := seedPageWorkspace(t, s, "ws")

	cases := []struct {
		name    string
		err     error
		want    string
		wantErr bool
	}{
		{"page", func() error { _, err := s.PageBySlug("missing"); return err }(), `page "missing" not found`, false},
		{"tag", func() error { _, err := s.UpdateTag("missing", nil, nil); return err }(), `tag "missing" not found`, false},
		{"comment", func() error { _, err := s.CommentByID(9999); return err }(), "comment 9999 not found", false},
		{"change", func() error { _, err := s.ChangeByID(9999); return err }(), "change 9999 not found", false},
		{"workspace by name", func() error { _, err := s.Workspace("missing"); return err }(), `workspace "missing" not found`, false},
		{"workspace by id", func() error { _, err := s.WorkspaceByID(9999); return err }(), "workspace 9999 not found", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil {
				t.Fatal("want an error")
			}
			if !errors.Is(tc.err, ErrNotFound) {
				t.Errorf("errors.Is(err, ErrNotFound) = false for %q", tc.err)
			}
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
			if strings.Contains(tc.err.Error(), "no rows") {
				t.Errorf("error leaks driver text: %q", tc.err)
			}
		})
	}

	// A real lookup failure must not be dressed up as "not found".
	missing := newTestStore(t)
	_ = missing.Close()
	_, err := missing.PageBySlug("x")
	if err == nil {
		t.Fatal("want an error from a closed store")
	}
	if errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), "not found") {
		t.Errorf("db failure reported as not found: %q", err)
	}

	// A page create conflict check still works after the sentinel swap.
	if _, err := createPage(s, wsID, "A", "d", "", "", "", "/o.html", "body", nil); err != nil {
		t.Fatalf("create page: %v", err)
	}
	if _, err := createPage(s, wsID, "A", "d", "", "", "", "/o.html", "body", nil); err == nil {
		t.Fatal("duplicate slug should fail")
	} else {
		var taken *SlugTakenError
		if !errors.As(err, &taken) {
			t.Errorf("duplicate slug error = %v, want *SlugTakenError", err)
		} else if taken.Workspace != "ws" {
			t.Errorf("SlugTakenError.Workspace = %q, want ws", taken.Workspace)
		}
	}
}
