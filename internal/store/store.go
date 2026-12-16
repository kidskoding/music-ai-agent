// Package store keeps a log of what the agent played, in SQLite on this
// machine or in a Databricks table.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	_ "github.com/databricks/databricks-sql-go"
	_ "modernc.org/sqlite"
)

// Event is one track that played, and how it went.
type Event struct {
	SessionID string
	TrackID   string
	TrackName string
	Mood      string
	Energy    float64
	Skipped   bool
	Reason    string
	Time      time.Time
}

type Store struct {
	db    *sql.DB
	table string
}

const columns = "session_id, track_id, track_name, mood, energy, skipped, reason, timestamp"

// OpenSQLite opens the event log at path, creating it if needed.
func OpenSQLite(ctx context.Context, path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_time_format=sqlite")
	if err != nil {
		return nil, err
	}
	// SQLite types: Databricks' STRING would give these columns numeric affinity.
	const schema = `CREATE TABLE IF NOT EXISTS agent_events (
		session_id TEXT, track_id TEXT, track_name TEXT, mood TEXT,
		energy REAL, skipped BOOLEAN, reason TEXT, timestamp TIMESTAMP)`
	return open(ctx, db, "agent_events", schema)
}

var tableName = regexp.MustCompile(`^[A-Za-z_]\w*(\.[A-Za-z_]\w*){0,2}$`)

// OpenDatabricks logs to table on a Databricks SQL warehouse, creating the
// table if needed. The table may be qualified as catalog.schema.table.
func OpenDatabricks(ctx context.Context, host, httpPath, token, table string) (*Store, error) {
	if !tableName.MatchString(table) {
		return nil, fmt.Errorf("store: %q isn't a valid Databricks table name", table)
	}
	db, err := sql.Open("databricks", fmt.Sprintf("token:%s@%s:443%s", token, host, httpPath))
	if err != nil {
		return nil, err
	}
	schema := `CREATE TABLE IF NOT EXISTS ` + table + ` (
		session_id STRING, track_id STRING, track_name STRING, mood STRING,
		energy DOUBLE, skipped BOOLEAN, reason STRING, timestamp TIMESTAMP)`
	return open(ctx, db, table, schema)
}

func open(ctx context.Context, db *sql.DB, table, schema string) (*Store, error) {
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return nil, errors.Join(fmt.Errorf("store: create %s: %w", table, err), db.Close())
	}
	return &Store{db: db, table: table}, nil
}

func (s *Store) Log(ctx context.Context, e Event) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO `+s.table+` (`+columns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.SessionID, e.TrackID, e.TrackName, e.Mood, e.Energy, e.Skipped, e.Reason, e.Time.UTC())
	if err != nil {
		return fmt.Errorf("store: log %s: %w", e.TrackName, err)
	}
	return nil
}

// SkippedSince returns the IDs of tracks skipped at or after since.
func (s *Store) SkippedSince(ctx context.Context, since time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT track_id FROM `+s.table+` WHERE skipped AND timestamp >= ?`, since.UTC())
	if err != nil {
		return nil, fmt.Errorf("store: read skips: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) Close() error {
	return s.db.Close()
}
