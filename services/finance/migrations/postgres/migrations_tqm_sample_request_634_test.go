// Migration round-trip test for 20261212031117 (TQM sample request). Local PostgreSQL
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

const (
	preTqmSampleRequest634 uint64 = 20261212031116
	tqmSampleRequest634Ver uint64 = 20261212031117
)

func TestTqmSampleRequest634Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "tqm_sample_request_634_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), tqmSampleRequest634Ver)
	require.NoError(t, m.UpTo(ctx, preTqmSampleRequest634))

	const tablesQ = `SELECT count(*) FROM information_schema.tables WHERE table_name IN
		('tqm_sample_request','tqm_sample_request_color','tqm_sample_request_advice',
		 'tqm_sample_advice_item','tqm_sample_request_history')`
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))

	require.NoError(t, m.UpTo(ctx, tqmSampleRequest634Ver))
	assert.Equal(t, 5, count(ctx, t, db, tablesQ))

	const ins = `INSERT INTO tqm_sample_request (type, request_no, customer_name, is_prospect, source_request_id,
		requester_user_id, requester_name) VALUES ($1, $2, 'cust', TRUE, $3, 'u1', 'User')`
	_, err = db.ExecContext(ctx, ins, "COLOR", "MGT-PD-001/2026", nil)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, ins, "COLOR", nil, 1)
	assert.Error(t, err, "source_request_id on a COLOR row must fail the CHECK")
	_, err = db.ExecContext(ctx, ins, "SAMPLE", "MGT-PD-001/2026", nil)
	assert.Error(t, err, "duplicate request_no must fail UNIQUE")
	_, err = db.ExecContext(ctx, ins, "SAMPLE", nil, 1)
	assert.NoError(t, err, "SAMPLE may reference a source")
	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_request (type, customer_code, customer_name, is_prospect,
		requester_user_id, requester_name) VALUES ('COLOR', NULL, 'c', FALSE, 'u1', 'U')`)
	assert.Error(t, err, "is_prospect must equal customer_code IS NULL")
	_, err = db.ExecContext(ctx, `INSERT INTO tqm_sample_request (type, status, customer_name, is_prospect,
		requester_user_id, requester_name) VALUES ('COLOR', 'UNSPECIFIED', 'c', TRUE, 'u1', 'U')`)
	assert.Error(t, err, "status CHECK")

	require.NoError(t, m.DownTo(ctx, preTqmSampleRequest634))
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))

	require.NoError(t, m.UpTo(ctx, tqmSampleRequest634Ver))
	assert.Equal(t, 5, count(ctx, t, db, tablesQ))
}
