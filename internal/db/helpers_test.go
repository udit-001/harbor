package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// createPage seeds a page with a slug derived from the title.
func createPage(s *Store, wsID int64, title, description, context, status, format, originPath, bodyText string, tagNames []string) (Page, error) {
	return s.CreatePage(wsID, Slugify(title), title, description, context, status, format, originPath, bodyText, tagNames)
}

func newTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	store, err := Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func seedWorkspace(t *testing.T, store *Store, name string) *WorkspaceStore {
	t.Helper()
	_, err := store.AddWorkspace(Workspace{Name: name, Path: "/tmp/" + name})
	if err != nil {
		t.Fatalf("seed workspace %s: %v", name, err)
	}
	wsStore, err := store.Workspace(name)
	if err != nil {
		t.Fatalf("get workspace %s: %v", name, err)
	}
	return wsStore
}

// checkoutAllConns holds every connection the pool will open, so a test can
// drive each one directly. The pool stays exhausted until cleanup, which also
// keeps store methods that need a checkout from running mid-test.
func checkoutAllConns(t *testing.T, pool *sql.DB) []*sql.Conn {
	t.Helper()
	ctx := context.Background()
	conns := make([]*sql.Conn, 0, maxOpenConns)
	t.Cleanup(func() {
		for _, c := range conns {
			_ = c.Close()
		}
	})
	for i := 0; i < maxOpenConns; i++ {
		c, err := pool.Conn(ctx)
		if err != nil {
			t.Fatalf("checkout conn %d: %v", i+1, err)
		}
		conns = append(conns, c)
	}
	return conns
}
