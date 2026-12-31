package db

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpen_MigrationsIdempotent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := Open(ctx, ":memory:")
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()

	// Re-running migrations must succeed without error.
	require.NoError(t, migrate(ctx, conn))

	rows, err := conn.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name`)
	require.NoError(t, err)
	defer func() { assert.NoError(t, rows.Close()) }()

	var tables []string
	for rows.Next() {
		var name string
		require.NoError(t, rows.Scan(&name))
		tables = append(tables, name)
	}
	require.NoError(t, rows.Err())

	for _, want := range []string{"users", "magic_links", "sessions", "passkeys", "webauthn_sessions"} {
		assert.Contains(t, tables, want)
	}
}

func TestMigrate_AddsAuthorToOldDatabase(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := Open(ctx, ":memory:")
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()
	// The users table as 0.1 made it, with an account in it.
	_, err = conn.ExecContext(ctx, `ALTER TABLE users DROP COLUMN author`)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, `INSERT INTO users (id, email, role, created_at) VALUES ('u1', 'a@example.com', 'admin', 1)`)
	require.NoError(t, err)

	require.NoError(t, migrate(ctx, conn))

	var email, author string
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT email, author FROM users`).Scan(&email, &author))
	assert.Equal(t, "a@example.com", email)
	assert.Empty(t, author)
}

func TestOpen_File(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	path := filepath.Join(t.TempDir(), "cms.db")
	conn, err := Open(ctx, path)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, `INSERT INTO users (id, email, role, author, created_at) VALUES ('u1', 'a@example.com', 'admin', 'hanako', 1)`)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	// Opening an existing database again keeps what is in it.
	conn, err = Open(ctx, path)
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()
	var author, journal string
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT author FROM users WHERE id = 'u1'`).Scan(&author))
	assert.Equal(t, "hanako", author)
	require.NoError(t, conn.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journal))
	assert.Equal(t, "wal", journal)
}

func TestOpen_DeletingUserRemovesCredentials(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := Open(ctx, ":memory:")
	require.NoError(t, err)
	defer func() { assert.NoError(t, conn.Close()) }()
	_, err = conn.ExecContext(ctx, `
		INSERT INTO users (id, email, role, created_at) VALUES ('u1', 'a@example.com', 'admin', 1);
		INSERT INTO magic_links (token_hash, user_id, expires_at) VALUES ('m', 'u1', 1);
		INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES ('s', 'u1', 1, 1);
		INSERT INTO passkeys (credential_id, user_id, data_json, name, created_at) VALUES ('p', 'u1', '{}', 'Passkey', 1);
		DELETE FROM users WHERE id = 'u1';`)
	require.NoError(t, err)

	var left int
	require.NoError(t, conn.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM magic_links) + (SELECT COUNT(*) FROM sessions) + (SELECT COUNT(*) FROM passkeys)`).Scan(&left))
	assert.Zero(t, left)

	// Nor can a session be made for an account that does not exist.
	_, err = conn.ExecContext(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at, created_at) VALUES ('s', 'u1', 1, 1)`)
	assert.Error(t, err)
}

func TestOpen_Error(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cancelled, cancelNow := context.WithCancel(ctx)
	cancelNow()

	dir := t.TempDir()
	notADatabase := filepath.Join(dir, "notes.txt")
	require.NoError(t, os.WriteFile(notADatabase, []byte("this is a text file, and not a SQLite database"), 0o600))
	// A database whose users is a view cannot be migrated.
	foreign := filepath.Join(dir, "foreign.db")
	conn, err := Open(ctx, foreign)
	require.NoError(t, err)
	_, err = conn.ExecContext(ctx, `DROP TABLE users; CREATE VIEW users AS SELECT 1 AS id`)
	require.NoError(t, err)
	require.NoError(t, conn.Close())

	tests := map[string]struct {
		ctx  context.Context
		path string
	}{
		"missing directory":  {ctx: ctx, path: filepath.Join(dir, "missing", "cms.db")},
		"not a database":     {ctx: ctx, path: notADatabase},
		"unmigratable users": {ctx: ctx, path: foreign},
		"cancelled":          {ctx: cancelled, path: ":memory:"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			conn, err := Open(tt.ctx, tt.path)
			assert.Error(t, err)
			assert.Nil(t, conn)
		})
	}
}
