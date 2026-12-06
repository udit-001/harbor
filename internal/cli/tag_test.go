package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/udit-001/harbor/internal/testenv"
)

// A bare `tag update ml` is refused rather than writing an empty description.
func TestTagUpdateWithoutFlagsKeepsDescription(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	runWithStore(t, []string{"tag", "create", "ml", "--description", "machine learning career goal"}, store)

	out, err := runWithStoreErr(t, []string{"tag", "update", "ml"}, store)
	if err == nil {
		t.Fatalf("bare update succeeded, want a nothing-to-update error:\n%s", out)
	}
	if !strings.Contains(err.Error(), "nothing to update") {
		t.Fatalf("error should say what to pass, got: %v", err)
	}

	tag, err := store.TagByName("ml")
	if err != nil {
		t.Fatalf("tag gone after the refused update: %v", err)
	}
	if tag.Description != "machine learning career goal" {
		t.Fatalf("bare update changed the description to %q", tag.Description)
	}
}

// A rename preserves the description and the page_tags join, which points at
// the tag id, so every page keeps its tag.
func TestTagRenameKeepsDescriptionAndPageAttachment(t *testing.T) {
	home := testenv.Sandbox(t)
	store, cleanup := newTestStore(t)
	defer cleanup()
	if _, err := createTestWorkspace(t, store, "ws", "ws", "the work", filepath.Join(home, "wsdir")); err != nil {
		t.Fatalf("seed workspace: %v", err)
	}
	runWithStore(t, []string{"tag", "create", "ml", "--description", "machine learning career goal"}, store)

	src := writeBodyFile(t, "<html><body><p>study plan</p></body></html>")
	runWithStore(t, []string{"page", "add", src, "--workspace", "ws", "--title", "study plan", "--tag", "ml"}, store)

	out := runWithStore(t, []string{"tag", "update", "ml", "--name", "ml-career"}, store)
	if !strings.Contains(out, "ml-career") {
		t.Fatalf("rename confirmation missing the new name:\n%s", out)
	}

	tag, err := store.TagByName("ml-career")
	if err != nil {
		t.Fatalf("renamed tag missing: %v", err)
	}
	if tag.Description != "machine learning career goal" {
		t.Fatalf("rename wiped the description: %q", tag.Description)
	}
	if _, err := store.TagByName("ml"); err == nil {
		t.Fatalf("old name ml still resolves after the rename")
	}

	tags, err := store.TagsForPage("study-plan")
	if err != nil {
		t.Fatalf("read page tags: %v", err)
	}
	if len(tags) != 1 || tags[0].Name != "ml-career" {
		t.Fatalf("page tag set after rename = %v, want [ml-career]", tagNames(tags))
	}
}

// A description-only update replaces the payload, and an explicit empty
// description clears it. Only the absence of the flag means "leave it alone".
func TestTagUpdateReplacesDescriptionOnly(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	runWithStore(t, []string{"tag", "create", "ml", "--description", "machine learning career goal"}, store)

	runWithStore(t, []string{"tag", "update", "ml", "--description", "revised career goal"}, store)
	tag, err := store.TagByName("ml")
	if err != nil {
		t.Fatalf("tag missing after the update: %v", err)
	}
	if tag.Description != "revised career goal" {
		t.Fatalf("description = %q, want the replacement", tag.Description)
	}

	runWithStore(t, []string{"tag", "update", "ml", "--description", ""}, store)
	tag, err = store.TagByName("ml")
	if err != nil {
		t.Fatalf("tag missing after the clear: %v", err)
	}
	if tag.Description != "" {
		t.Fatalf("explicit empty --description did not clear the payload: %q", tag.Description)
	}
}

func TestTagRenameOntoExistingNameFails(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	runWithStore(t, []string{"tag", "create", "ml", "--description", "machine learning career goal"}, store)
	runWithStore(t, []string{"tag", "create", "career", "--description", "career moves"}, store)

	out, err := runWithStoreErr(t, []string{"tag", "update", "ml", "--name", "career"}, store)
	if err == nil {
		t.Fatalf("rename onto an existing tag succeeded:\n%s", out)
	}
	if !strings.Contains(err.Error(), "career") {
		t.Fatalf("collision error does not name the tag it collided with: %v", err)
	}

	for name, want := range map[string]string{"ml": "machine learning career goal", "career": "career moves"} {
		tag, err := store.TagByName(name)
		if err != nil {
			t.Fatalf("tag %q missing after the refused rename: %v", name, err)
		}
		if tag.Description != want {
			t.Fatalf("refused rename changed %q description to %q", name, tag.Description)
		}
	}
}

func TestTagRenameJSONReportsPatchedTag(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	runWithStore(t, []string{"tag", "create", "ml", "--description", "machine learning career goal"}, store)

	out := runWithStore(t, []string{"tag", "update", "ml", "--name", "ml-career", "--json"}, store)
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("--json output not parseable: %v\n%s", err, out)
	}
	if got["name"] != "ml-career" {
		t.Fatalf("--json name = %v, want ml-career", got["name"])
	}
	if got["description"] != "machine learning career goal" {
		t.Fatalf("--json description = %v, want the preserved payload", got["description"])
	}
}
