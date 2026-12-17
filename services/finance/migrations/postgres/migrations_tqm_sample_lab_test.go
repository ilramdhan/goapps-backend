// Migration round-trip test for 20261217031343 (TQM sample lab trial). Local PostgreSQL
// only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

const tqmSampleLabVer uint64 = 20261217031343

func TestTqmSampleLabMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "tqm_sample_lab_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), tqmSampleLabVer)
	require.NoError(t, m.UpTo(ctx, tqmSampleRequest634Ver))

	const tablesQ = `SELECT count(*) FROM information_schema.tables WHERE table_name IN
		('tqm_sample_lab_trial','tqm_sample_lab_result')`
	const fkQ = `SELECT count(*) FROM pg_constraint WHERE conname = 'fk_tqm_sample_request_source_variant'`
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))

	require.NoError(t, m.UpTo(ctx, tqmSampleLabVer))
	assert.Equal(t, 2, count(ctx, t, db, tablesQ))
	assert.Equal(t, 1, count(ctx, t, db, fkQ))

	var reqID, supID, trialID int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_request (type, customer_name, is_prospect,
		requester_user_id, requester_name) VALUES ('COLOR', 'c', TRUE, 'u1', 'U') RETURNING request_id`).Scan(&reqID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_supplier (code, name) VALUES ('S1', 'Sup')
		RETURNING supplier_id`).Scan(&supID))
	const insTrial = `INSERT INTO tqm_sample_lab_trial (request_id, trial_no, status, supplier_id, qty_bobbin, sent_at, sent_by)
		VALUES ($1, $2, $3, $4, $5, NOW(), 'u1') RETURNING trial_id`
	require.NoError(t, db.QueryRowContext(ctx, insTrial, reqID, "TQM/001/I/2027", "SENT", supID, 0).Scan(&trialID))
	assert.Error(t, db.QueryRowContext(ctx, insTrial, reqID, "TQM/002/I/2027", "ACCEPTED", supID, 0).Scan(new(int64)),
		"second open trial must fail the partial unique index")
	assert.Error(t, db.QueryRowContext(ctx, insTrial, reqID, "TQM/001/I/2027", "DONE", supID, 0).Scan(new(int64)), "trial_no UNIQUE")
	assert.Error(t, db.QueryRowContext(ctx, insTrial, reqID, "TQM/003/I/2027", "DONE", supID, -1).Scan(new(int64)), "qty_bobbin CHECK")
	assert.Error(t, db.QueryRowContext(ctx, insTrial, reqID, "TQM/004/I/2027", "OPEN", supID, 0).Scan(new(int64)), "status CHECK")
	assert.NoError(t, db.QueryRowContext(ctx, insTrial, reqID, "TQM/005/I/2027", "DONE", supID, 0).Scan(new(int64)),
		"closed trials do not count as open")

	const insVar = `INSERT INTO tqm_sample_lab_result (trial_id, dev_no, result) VALUES ($1, $2, $3)`
	_, err = db.ExecContext(ctx, insVar, trialID, "D1", nil)
	assert.NoError(t, err, "result may be NULL (undecided)")
	_, err = db.ExecContext(ctx, insVar, trialID, "D2", "MAYBE")
	assert.Error(t, err, "result CHECK")
	_, err = db.ExecContext(ctx, `UPDATE tqm_sample_request SET source_variant_id = 999999 WHERE request_id = $1`, reqID)
	assert.Error(t, err, "source_variant_id must FK-resolve")

	up, err := os.ReadFile("20261217031343_create_tqm_sample_lab.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(up))
	require.NoError(t, err, "up is idempotent")
	assert.Equal(t, 1, count(ctx, t, db, fkQ))

	require.NoError(t, m.DownTo(ctx, tqmSampleRequest634Ver))
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))
	assert.Equal(t, 0, count(ctx, t, db, fkQ))

	require.NoError(t, m.UpTo(ctx, tqmSampleLabVer))
	assert.Equal(t, 2, count(ctx, t, db, tablesQ))
	assert.Equal(t, 1, count(ctx, t, db, fkQ))
}
