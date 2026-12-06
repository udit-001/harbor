package db

import (
	"fmt"
	"strings"
)

// Tags are first-class grouping objects shared by pages (via page_tags). The
// description is the semantic payload that powers tag-description search.

const tagColumns = `id, name, description, created_at, updated_at`

func scanTag(row interface{ Scan(...any) error }) (Tag, error) {
	var t Tag
	err := row.Scan(&t.ID, &t.Name, &t.Description, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func scanTags(rows RowScanner) ([]Tag, error) {
	return scanRows(rows, "tag", scanTag)
}

// TagByName returns a single tag by its unique name.
func (s *Store) TagByName(name string) (Tag, error) {
	row := s.db.QueryRow("SELECT "+tagColumns+" FROM tags WHERE name = ?", name)
	tag, err := scanTag(row)
	if err != nil {
		return Tag{}, err
	}
	return tag, nil
}

// CreateTag adds a NEW tag with the given description. Fails if a tag with
// that name already exists — description mutation belongs to UpdateTag, and
// add-or-update would silently clobber an existing tag's semantic payload.
func (s *Store) CreateTag(name, description string) (Tag, error) {
	if _, err := s.TagByName(name); err == nil {
		return Tag{}, fmt.Errorf("tag %q already exists — use 'tag update' to change its description", name)
	}
	now := nowTimestamp()
	if _, err := s.db.Exec(
		"INSERT INTO tags (name, description, created_at, updated_at) VALUES (?, ?, ?, ?)",
		name, description, now, now,
	); err != nil {
		return Tag{}, fmt.Errorf("create tag %q: %w", name, err)
	}
	return s.TagByName(name)
}

// ListTags lists all tags ordered by name.
func (s *Store) ListTags() ([]Tag, error) {
	rows, err := s.db.Query("SELECT " + tagColumns + " FROM tags ORDER BY name ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTags(rows)
}

// UpdateTag patches a tag's mutable fields: its name and/or its description.
// A nil field is left alone, so a rename never touches the description.
// updated_at moves only when a field actually changes.
func (s *Store) UpdateTag(name string, newName, description *string) (Tag, error) {
	current, err := s.TagByName(name)
	if err != nil {
		return Tag{}, fmt.Errorf("tag %q not found: %w", name, err)
	}

	sets := make([]string, 0, 3)
	args := make([]any, 0, 4)
	finalName := current.Name

	if newName != nil {
		renamed := strings.TrimSpace(*newName)
		if renamed == "" {
			return Tag{}, fmt.Errorf("tag name cannot be empty")
		}
		if renamed != current.Name {
			if _, err := s.TagByName(renamed); err == nil {
				return Tag{}, fmt.Errorf("cannot rename tag %q to %q — that name already exists", name, renamed)
			}
			sets = append(sets, "name = ?")
			args = append(args, renamed)
			finalName = renamed
		}
	}
	// An explicit empty description clears the payload on purpose; only the
	// absence of the flag means "leave the current description alone".
	if description != nil && *description != current.Description {
		sets = append(sets, "description = ?")
		args = append(args, *description)
	}
	if len(sets) == 0 {
		return current, nil
	}

	sets = append(sets, "updated_at = ?")
	args = append(args, nowTimestamp(), current.ID)
	if _, err := s.db.Exec("UPDATE tags SET "+strings.Join(sets, ", ")+" WHERE id = ?", args...); err != nil {
		return Tag{}, fmt.Errorf("update tag %q: %w", name, err)
	}
	return s.TagByName(finalName)
}

// DeleteTag permanently removes a tag and its associations (cascade).
func (s *Store) DeleteTag(name string) error {
	res, err := s.db.Exec("DELETE FROM tags WHERE name = ?", name)
	if err != nil {
		return fmt.Errorf("delete tag %q: %w", name, err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("tag %q not found", name)
	}
	return nil
}
