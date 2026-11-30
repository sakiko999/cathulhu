package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Workspace struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	RootPath  string `json:"root_path"`
	Kind      string `json:"kind"` // "git" | "folder"
	CreatedAt int64  `json:"created_at"`
}

type Session struct {
	ID                string `json:"id"`
	WorkspaceID       string `json:"workspace_id"`
	ParentSessionID   string `json:"parent_session_id,omitempty"`
	Title             string `json:"title"`
	Role              string `json:"role"` // "coordinator" | "worker"
	Tier              string `json:"tier"` // "smart" | "flash"
	Provider          string `json:"provider"`
	Model             string `json:"model"`
	Effort            string `json:"effort"`
	WorkDir           string `json:"work_dir"`
	Branch            string `json:"branch,omitempty"`
	ProviderSessionID string `json:"provider_session_id,omitempty"`
	Status            string `json:"status"` // "idle" | "running" | "waiting_approval" | "waiting_reply" | "done" | "error"
	CreatedAt         int64  `json:"created_at"`
	UpdatedAt         int64  `json:"updated_at"`
}

type JournalEntry struct {
	Seq       int64           `json:"seq"`
	SessionID string          `json:"session_id"`
	TurnID    string          `json:"turn_id,omitempty"`
	Kind      string          `json:"kind"` // "user" | "assistant" | "reasoning" | "tool" | "approval" | "mail" | "error"
	Role      string          `json:"role,omitempty"`
	Text      string          `json:"text,omitempty"`
	Meta      json.RawMessage `json:"meta,omitempty"`
	CreatedAt int64           `json:"created_at"`
}

type Task struct {
	ID                   string `json:"id"`
	WorkspaceID          string `json:"workspace_id"`
	CoordinatorSessionID string `json:"coordinator_session_id"`
	WorkerSessionID      string `json:"worker_session_id"`
	Tier                 string `json:"tier"`
	Spec                 string `json:"spec"`
	WorkDir              string `json:"work_dir"`
	Branch               string `json:"branch,omitempty"`
	Status               string `json:"status"` // "running" | "blocked" | "completed" | "failed"
	Summary              string `json:"summary,omitempty"`
	CreatedAt            int64  `json:"created_at"`
	UpdatedAt            int64  `json:"updated_at"`
}

type MailMessage struct {
	ID            string `json:"id"`
	WorkspaceID   string `json:"workspace_id"`
	TaskID        string `json:"task_id,omitempty"`
	FromSessionID string `json:"from_session_id"`
	ToSessionID   string `json:"to_session_id"`
	Kind          string `json:"kind"` // "dispatch" | "question" | "reply" | "done" | "status" | "escalation"
	Body          string `json:"body"`
	OperationID   string `json:"operation_id,omitempty"`
	DeliveryState string `json:"delivery_state"` // "pending" | "delivered" | "acked"
	CreatedAt     int64  `json:"created_at"`
}

type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, err
	}
	// Single-writer discipline avoids SQLITE_BUSY under concurrent goroutines.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(`
		PRAGMA journal_mode = WAL;
		PRAGMA foreign_keys = ON;
		PRAGMA busy_timeout = 5000;
	`); err != nil {
		_ = db.Close()
		return nil, err
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	const schema = `
CREATE TABLE IF NOT EXISTS workspaces (
	id         TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	root_path  TEXT NOT NULL UNIQUE,
	kind       TEXT NOT NULL,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
	id                  TEXT PRIMARY KEY,
	workspace_id        TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	parent_session_id   TEXT NOT NULL DEFAULT '',
	title               TEXT NOT NULL,
	role                TEXT NOT NULL,
	tier                TEXT NOT NULL,
	provider            TEXT NOT NULL,
	model               TEXT NOT NULL,
	effort              TEXT NOT NULL,
	work_dir            TEXT NOT NULL,
	branch              TEXT NOT NULL DEFAULT '',
	provider_session_id TEXT NOT NULL DEFAULT '',
	status              TEXT NOT NULL,
	created_at          INTEGER NOT NULL,
	updated_at          INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sessions_workspace ON sessions(workspace_id, created_at);

CREATE TABLE IF NOT EXISTS journal_entries (
	seq        INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
	turn_id    TEXT NOT NULL DEFAULT '',
	kind       TEXT NOT NULL,
	role       TEXT NOT NULL DEFAULT '',
	text       TEXT NOT NULL DEFAULT '',
	meta       TEXT NOT NULL DEFAULT '{}',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_journal_session ON journal_entries(session_id, seq);

CREATE TABLE IF NOT EXISTS tasks (
	id                     TEXT PRIMARY KEY,
	workspace_id           TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	coordinator_session_id TEXT NOT NULL,
	worker_session_id      TEXT NOT NULL,
	tier                   TEXT NOT NULL,
	spec                   TEXT NOT NULL,
	work_dir               TEXT NOT NULL,
	branch                 TEXT NOT NULL DEFAULT '',
	status                 TEXT NOT NULL,
	summary                TEXT NOT NULL DEFAULT '',
	created_at             INTEGER NOT NULL,
	updated_at             INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_workspace ON tasks(workspace_id, created_at);

CREATE TABLE IF NOT EXISTS mailbox_messages (
	id              TEXT PRIMARY KEY,
	workspace_id    TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
	task_id         TEXT NOT NULL DEFAULT '',
	from_session_id TEXT NOT NULL,
	to_session_id   TEXT NOT NULL,
	kind            TEXT NOT NULL,
	body            TEXT NOT NULL,
	operation_id    TEXT NOT NULL DEFAULT '',
	delivery_state  TEXT NOT NULL,
	created_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mail_to ON mailbox_messages(to_session_id, created_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_mail_op ON mailbox_messages(operation_id) WHERE operation_id != '';
`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) CreateWorkspace(w Workspace) error {
	if w.CreatedAt == 0 {
		w.CreatedAt = time.Now().UnixMilli()
	}
	_, err := s.db.Exec(
		`INSERT INTO workspaces(id, name, root_path, kind, created_at) VALUES(?, ?, ?, ?, ?)`,
		w.ID, w.Name, w.RootPath, w.Kind, w.CreatedAt,
	)
	return err
}

func (s *Store) ListWorkspaces() ([]Workspace, error) {
	rows, err := s.db.Query(`SELECT id, name, root_path, kind, created_at FROM workspaces ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Workspace
	for rows.Next() {
		var w Workspace
		if err := rows.Scan(&w.ID, &w.Name, &w.RootPath, &w.Kind, &w.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) GetWorkspace(id string) (Workspace, error) {
	var w Workspace
	err := s.db.QueryRow(`SELECT id, name, root_path, kind, created_at FROM workspaces WHERE id = ?`, id).
		Scan(&w.ID, &w.Name, &w.RootPath, &w.Kind, &w.CreatedAt)
	return w, err
}

func (s *Store) CreateSession(sess Session) error {
	now := time.Now().UnixMilli()
	if sess.CreatedAt == 0 {
		sess.CreatedAt = now
	}
	if sess.UpdatedAt == 0 {
		sess.UpdatedAt = now
	}
	_, err := s.db.Exec(`
		INSERT INTO sessions(
			id, workspace_id, parent_session_id, title, role, tier,
			provider, model, effort, work_dir, branch, provider_session_id,
			status, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.ID, sess.WorkspaceID, sess.ParentSessionID, sess.Title, sess.Role, sess.Tier,
		sess.Provider, sess.Model, sess.Effort, sess.WorkDir, sess.Branch, sess.ProviderSessionID,
		sess.Status, sess.CreatedAt, sess.UpdatedAt,
	)
	return err
}

func (s *Store) GetSession(id string) (Session, error) {
	var sess Session
	err := s.db.QueryRow(`
		SELECT id, workspace_id, parent_session_id, title, role, tier,
		       provider, model, effort, work_dir, branch, provider_session_id,
		       status, created_at, updated_at
		FROM sessions WHERE id = ?`, id,
	).Scan(
		&sess.ID, &sess.WorkspaceID, &sess.ParentSessionID, &sess.Title, &sess.Role, &sess.Tier,
		&sess.Provider, &sess.Model, &sess.Effort, &sess.WorkDir, &sess.Branch, &sess.ProviderSessionID,
		&sess.Status, &sess.CreatedAt, &sess.UpdatedAt,
	)
	return sess, err
}

func (s *Store) ListSessions(workspaceID string) ([]Session, error) {
	rows, err := s.db.Query(`
		SELECT id, workspace_id, parent_session_id, title, role, tier,
		       provider, model, effort, work_dir, branch, provider_session_id,
		       status, created_at, updated_at
		FROM sessions WHERE workspace_id = ? ORDER BY created_at ASC`, workspaceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var sess Session
		if err := rows.Scan(
			&sess.ID, &sess.WorkspaceID, &sess.ParentSessionID, &sess.Title, &sess.Role, &sess.Tier,
			&sess.Provider, &sess.Model, &sess.Effort, &sess.WorkDir, &sess.Branch, &sess.ProviderSessionID,
			&sess.Status, &sess.CreatedAt, &sess.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

func (s *Store) UpdateSessionStatus(id, status string) error {
	_, err := s.db.Exec(`UPDATE sessions SET status = ?, updated_at = ? WHERE id = ?`, status, time.Now().UnixMilli(), id)
	return err
}

func (s *Store) UpdateProviderSessionID(id, providerSessionID string) error {
	_, err := s.db.Exec(`UPDATE sessions SET provider_session_id = ?, updated_at = ? WHERE id = ?`, providerSessionID, time.Now().UnixMilli(), id)
	return err
}

func (s *Store) AppendJournal(e JournalEntry) (int64, error) {
	if e.CreatedAt == 0 {
		e.CreatedAt = time.Now().UnixMilli()
	}
	meta := "{}"
	if len(e.Meta) > 0 {
		meta = string(e.Meta)
	}
	res, err := s.db.Exec(`
		INSERT INTO journal_entries(session_id, turn_id, kind, role, text, meta, created_at)
		VALUES(?, ?, ?, ?, ?, ?, ?)`,
		e.SessionID, e.TurnID, e.Kind, e.Role, e.Text, meta, e.CreatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) ListJournal(sessionID string, limit int) ([]JournalEntry, error) {
	if limit <= 0 {
		limit = 200
	}
	rows, err := s.db.Query(`
		SELECT seq, session_id, turn_id, kind, role, text, meta, created_at
		FROM journal_entries WHERE session_id = ? ORDER BY seq ASC LIMIT ?`, sessionID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JournalEntry
	for rows.Next() {
		var e JournalEntry
		var metaStr string
		if err := rows.Scan(&e.Seq, &e.SessionID, &e.TurnID, &e.Kind, &e.Role, &e.Text, &metaStr, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Meta = json.RawMessage(metaStr)
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) CreateTask(t Task) error {
	now := time.Now().UnixMilli()
	if t.CreatedAt == 0 {
		t.CreatedAt = now
	}
	if t.UpdatedAt == 0 {
		t.UpdatedAt = now
	}
	_, err := s.db.Exec(`
		INSERT INTO tasks(
			id, workspace_id, coordinator_session_id, worker_session_id,
			tier, spec, work_dir, branch, status, summary, created_at, updated_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.WorkspaceID, t.CoordinatorSessionID, t.WorkerSessionID,
		t.Tier, t.Spec, t.WorkDir, t.Branch, t.Status, t.Summary, t.CreatedAt, t.UpdatedAt,
	)
	return err
}

func (s *Store) UpdateTaskStatus(id, status, summary string) error {
	_, err := s.db.Exec(
		`UPDATE tasks SET status = ?, summary = ?, updated_at = ? WHERE id = ?`,
		status, summary, time.Now().UnixMilli(), id,
	)
	return err
}

func (s *Store) GetTask(id string) (Task, error) {
	var t Task
	err := s.db.QueryRow(`
		SELECT id, workspace_id, coordinator_session_id, worker_session_id,
		       tier, spec, work_dir, branch, status, summary, created_at, updated_at
		FROM tasks WHERE id = ?`, id,
	).Scan(
		&t.ID, &t.WorkspaceID, &t.CoordinatorSessionID, &t.WorkerSessionID,
		&t.Tier, &t.Spec, &t.WorkDir, &t.Branch, &t.Status, &t.Summary, &t.CreatedAt, &t.UpdatedAt,
	)
	return t, err
}

func (s *Store) GetTaskByWorkerSession(workerSessionID string) (Task, error) {
	var t Task
	err := s.db.QueryRow(`
		SELECT id, workspace_id, coordinator_session_id, worker_session_id,
		       tier, spec, work_dir, branch, status, summary, created_at, updated_at
		FROM tasks WHERE worker_session_id = ? ORDER BY created_at DESC LIMIT 1`, workerSessionID,
	).Scan(
		&t.ID, &t.WorkspaceID, &t.CoordinatorSessionID, &t.WorkerSessionID,
		&t.Tier, &t.Spec, &t.WorkDir, &t.Branch, &t.Status, &t.Summary, &t.CreatedAt, &t.UpdatedAt,
	)
	return t, err
}

func (s *Store) ListTasks(workspaceID string) ([]Task, error) {
	rows, err := s.db.Query(`
		SELECT id, workspace_id, coordinator_session_id, worker_session_id,
		       tier, spec, work_dir, branch, status, summary, created_at, updated_at
		FROM tasks WHERE workspace_id = ? ORDER BY created_at DESC`, workspaceID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(
			&t.ID, &t.WorkspaceID, &t.CoordinatorSessionID, &t.WorkerSessionID,
			&t.Tier, &t.Spec, &t.WorkDir, &t.Branch, &t.Status, &t.Summary, &t.CreatedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) InsertMail(m MailMessage) (bool, error) {
	if m.CreatedAt == 0 {
		m.CreatedAt = time.Now().UnixMilli()
	}
	if m.DeliveryState == "" {
		m.DeliveryState = "pending"
	}
	res, err := s.db.Exec(`
		INSERT OR IGNORE INTO mailbox_messages(
			id, workspace_id, task_id, from_session_id, to_session_id,
			kind, body, operation_id, delivery_state, created_at
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.WorkspaceID, m.TaskID, m.FromSessionID, m.ToSessionID,
		m.Kind, m.Body, m.OperationID, m.DeliveryState, m.CreatedAt,
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) MarkMailDelivered(id string) error {
	_, err := s.db.Exec(`UPDATE mailbox_messages SET delivery_state = 'delivered' WHERE id = ?`, id)
	return err
}

func (s *Store) ListWorkspaceMail(workspaceID string, limit int) ([]MailMessage, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.db.Query(`
		SELECT id, workspace_id, task_id, from_session_id, to_session_id,
		       kind, body, operation_id, delivery_state, created_at
		FROM mailbox_messages WHERE workspace_id = ? ORDER BY created_at DESC LIMIT ?`, workspaceID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MailMessage
	for rows.Next() {
		var m MailMessage
		if err := rows.Scan(
			&m.ID, &m.WorkspaceID, &m.TaskID, &m.FromSessionID, &m.ToSessionID,
			&m.Kind, &m.Body, &m.OperationID, &m.DeliveryState, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) GetMail(id string) (MailMessage, error) {
	var m MailMessage
	err := s.db.QueryRow(`
		SELECT id, workspace_id, task_id, from_session_id, to_session_id,
		       kind, body, operation_id, delivery_state, created_at
		FROM mailbox_messages WHERE id = ?`, id,
	).Scan(
		&m.ID, &m.WorkspaceID, &m.TaskID, &m.FromSessionID, &m.ToSessionID,
		&m.Kind, &m.Body, &m.OperationID, &m.DeliveryState, &m.CreatedAt,
	)
	if err != nil {
		return m, fmt.Errorf("get mail %s: %w", id, err)
	}
	return m, nil
}
