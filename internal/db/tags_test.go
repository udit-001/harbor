package db

import "testing"

// TestUpdateTagWithNothingToSetWritesNothing pins the no-op half of the patch
// contract. The CLI refuses an empty invocation, so this reaches the store
// directly. updated_at is pinned to a known old value so any write shows up as
// a moved timestamp even within the same millisecond.
func TestUpdateTagWithNothingToSetWritesNothing(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.CreateTag("ml", "machine learning career goal"); err != nil {
		t.Fatalf("create tag: %v", err)
	}
	const pinned = "2020-01-01 00:00:00.000"
	if _, err := s.db.Exec("UPDATE tags SET updated_at = ? WHERE name = ?", pinned, "ml"); err != nil {
		t.Fatalf("pin updated_at: %v", err)
	}

	self := "ml"
	for _, tc := range []struct {
		label   string
		newName *string
		desc    *string
	}{
		{"both nil", nil, nil},
		{"own name", &self, nil},
	} {
		got, err := s.UpdateTag("ml", tc.newName, tc.desc)
		if err != nil {
			t.Fatalf("%s: update tag: %v", tc.label, err)
		}
		if got.Name != "ml" || got.Description != "machine learning career goal" {
			t.Fatalf("%s: returned %+v", tc.label, got)
		}
		if got.UpdatedAt != pinned {
			t.Fatalf("%s: updated_at moved from %q to %q with no field changed", tc.label, pinned, got.UpdatedAt)
		}
	}

	// Positive control: a real change does move the timestamp, so the checks
	// above can actually observe a bump.
	revised := "revised career goal"
	moved, err := s.UpdateTag("ml", nil, &revised)
	if err != nil {
		t.Fatalf("update description: %v", err)
	}
	if moved.Description != revised {
		t.Fatalf("description = %q, want the replacement", moved.Description)
	}
	if moved.UpdatedAt == pinned {
		t.Fatalf("a real change left updated_at at %q", pinned)
	}
}

// A new name is trimmed before it is stored, and a name that is blank after
// trimming is rejected rather than stored, so the rename path cannot create a
// tag nobody can address.
func TestUpdateTagNormalizesNewName(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.CreateTag("ml", "machine learning career goal"); err != nil {
		t.Fatalf("create tag: %v", err)
	}

	blank := "  "
	if _, err := s.UpdateTag("ml", &blank, nil); err == nil {
		t.Fatalf("rename to a blank name succeeded")
	}
	tag, err := s.TagByName("ml")
	if err != nil {
		t.Fatalf("tag missing after the refused rename: %v", err)
	}
	if tag.Description != "machine learning career goal" {
		t.Fatalf("refused rename changed the description to %q", tag.Description)
	}

	padded := "  ml-career  "
	if _, err := s.UpdateTag("ml", &padded, nil); err != nil {
		t.Fatalf("rename with surrounding space: %v", err)
	}
	if _, err := s.TagByName("ml-career"); err != nil {
		t.Fatalf("rename stored the untrimmed name: %v", err)
	}
}
