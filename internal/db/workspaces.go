package db

import "fmt"

const wsColumns = `id, name, topic, description, path, created_by_harbor, created_at`

func scanWorkspace(row interface{ Scan(...any) error }) (Workspace, error) {
	var w Workspace
	err := row.Scan(&w.ID, &w.Name, &w.Topic, &w.Description, &w.Path, &w.CreatedByHarbor, &w.CreatedAt)
	return w, err
}

func scanWorkspaces(rows RowScanner) ([]Workspace, error) {
	return scanRows(rows, "workspace", scanWorkspace)
}

// GetWorkspaces returns all workspaces, newest first.
func (s *Store) GetWorkspaces() ([]Workspace, error) {
	rows, err := s.db.Query(fmt.Sprintf("SELECT %s FROM workspaces ORDER BY created_at DESC, id DESC", wsColumns))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanWorkspaces(rows)
}

// GetWorkspace returns a single workspace by ID.
func (s *Store) GetWorkspace(id int64) (Workspace, error) {
	row := s.db.QueryRow(fmt.Sprintf("SELECT %s FROM workspaces WHERE id = ?", wsColumns), id)
	return scanWorkspace(row)
}

// GetWorkspaceByName returns a workspace by its name.
func (s *Store) GetWorkspaceByName(name string) (Workspace, error) {
	row := s.db.QueryRow(fmt.Sprintf("SELECT %s FROM workspaces WHERE name = ?", wsColumns), name)
	return scanWorkspace(row)
}

// AddWorkspace inserts a workspace row. It touches no filesystem: the folder,
// its seed assets, and the ownership record belong to internal/workspaces,
// which is the only code that creates or removes a workspace directory.
func (s *Store) AddWorkspace(w Workspace) (Workspace, error) {
	now := nowTimestamp()
	result, err := s.db.Exec(
		`INSERT INTO workspaces (name, topic, description, path, created_by_harbor, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		w.Name, w.Topic, w.Description, w.Path, w.CreatedByHarbor, now,
	)
	if err != nil {
		return Workspace{}, fmt.Errorf("add workspace: %w", err)
	}
	id, _ := result.LastInsertId()
	w.ID = id
	w.CreatedAt = now
	return w, nil
}

// UpdateWorkspaceTopic updates the topic field.
func (s *Store) UpdateWorkspaceTopic(id int64, topic string) error {
	_, err := s.db.Exec("UPDATE workspaces SET topic = ? WHERE id = ?", topic, id)
	return err
}

// DeleteWorkspace deletes a workspace.
func (s *Store) DeleteWorkspace(id int64) error {
	result, err := s.db.Exec("DELETE FROM workspaces WHERE id = ?", id)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Errorf("workspace %d not found", id)
	}
	return nil
}

// WorkspaceCount returns total number of workspaces.
func (s *Store) WorkspaceCount() (int, error) {
	var count int
	err := s.db.Get(&count, "SELECT COUNT(*) FROM workspaces")
	return count, err
}
