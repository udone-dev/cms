package db

import (
	"context"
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

	for _, want := range []string{"users", "magic_links", "sessions", "passkeys", "webauthn_sessions", "drafts"} {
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
