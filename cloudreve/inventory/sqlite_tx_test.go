package inventory

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestFailedCommitDoesNotPoisonConnection guards against the SQLite driver
// leaving the pooled connection inside the old transaction when COMMIT fails
// (modernc.org/sqlite issue #2, fixed in v1.47.0). A poisoned connection makes
// every later BEGIN fail with "cannot start a transaction within a transaction"
// until the process is restarted.
func TestFailedCommitDoesNotPoisonConnection(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "commit_failure.db")

	writer, err := sql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	defer writer.Close()
	writer.SetMaxOpenConns(1)

	reader, err := sql.Open("sqlite3", dbPath)
	require.NoError(t, err)
	defer reader.Close()
	reader.SetMaxOpenConns(1)

	_, err = writer.Exec("CREATE TABLE t (id INTEGER PRIMARY KEY, v TEXT)")
	require.NoError(t, err)

	// Reader keeps a SHARED lock so the writer's COMMIT cannot upgrade to
	// EXCLUSIVE and fails with SQLITE_BUSY.
	rtx, err := reader.Begin()
	require.NoError(t, err)
	var count int
	require.NoError(t, rtx.QueryRow("SELECT COUNT(*) FROM t").Scan(&count))

	wtx, err := writer.Begin()
	require.NoError(t, err)
	_, err = wtx.Exec("INSERT INTO t (v) VALUES ('rolled-back')")
	require.NoError(t, err)
	_, err = wtx.Exec("PRAGMA busy_timeout = 100")
	require.NoError(t, err)

	err = wtx.Commit()
	require.Error(t, err, "COMMIT must fail while the reader holds a shared lock")

	require.NoError(t, rtx.Rollback())

	// The writer connection must be clean again: a new transaction has to begin
	// and commit without "cannot start a transaction within a transaction".
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx2, err := writer.BeginTx(ctx, nil)
	require.NoError(t, err, "connection poisoned by failed COMMIT")
	_, err = tx2.Exec("INSERT INTO t (v) VALUES ('committed')")
	require.NoError(t, err)
	require.NoError(t, tx2.Commit())

	require.NoError(t, writer.QueryRow("SELECT COUNT(*) FROM t WHERE v = 'rolled-back'").Scan(&count))
	require.Equal(t, 0, count)
	require.NoError(t, writer.QueryRow("SELECT COUNT(*) FROM t WHERE v = 'committed'").Scan(&count))
	require.Equal(t, 1, count)
}
