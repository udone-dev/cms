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
