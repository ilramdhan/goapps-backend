// Migration round-trip test for 20261217031345 (TQM sample attachment). Local PostgreSQL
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

const tqmSampleAttachmentVer uint64 = 20261217031345

func TestTqmSampleAttachmentMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "tqm_sample_attachment_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), tqmSampleAttachmentVer)
	require.NoError(t, m.UpTo(ctx, tqmSampleShipmentVer))

	const tableQ = `SELECT count(*) FROM information_schema.tables WHERE table_name = 'tqm_sample_attachment'`
	assert.Equal(t, 0, count(ctx, t, db, tableQ))
	require.NoError(t, m.UpTo(ctx, tqmSampleAttachmentVer))
	assert.Equal(t, 1, count(ctx, t, db, tableQ))

	var reqID, trialID, variantID, supID int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_request (type, customer_name, is_prospect, requester_user_id, requester_name)
		VALUES ('COLOR', 'c', TRUE, 'u1', 'U') RETURNING request_id`).Scan(&reqID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_supplier (code, name) VALUES ('S1', 'Sup') RETURNING supplier_id`).Scan(&supID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_lab_trial (request_id, trial_no, supplier_id, sent_at, sent_by)
		VALUES ($1, 'T/1', $2, NOW(), 'u1') RETURNING trial_id`, reqID, supID).Scan(&trialID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_lab_result (trial_id, dev_no) VALUES ($1, 'D1') RETURNING variant_id`, trialID).Scan(&variantID))

	const ins = `INSERT INTO tqm_sample_attachment (request_id, variant_id, filename, mime_type, size_bytes, storage_key, uploaded_by)
		VALUES ($1, $2, 'a.png', 'image/png', $3, $4, 'u1')`
	_, err = db.ExecContext(ctx, ins, reqID, variantID, 10485760, "k1")
	assert.NoError(t, err, "exactly 10 MB is allowed")
	_, err = db.ExecContext(ctx, ins, reqID, nil, 1, "k2")
	assert.NoError(t, err, "variant_id may be NULL")
	_, err = db.ExecContext(ctx, ins, reqID, nil, 10485761, "k3")
	assert.Error(t, err, "size CHECK upper bound")
	_, err = db.ExecContext(ctx, ins, reqID, nil, 0, "k4")
	assert.Error(t, err, "size CHECK lower bound")
	_, err = db.ExecContext(ctx, ins, reqID, nil, 1, "k1")
	assert.Error(t, err, "storage_key UNIQUE")
	_, err = db.ExecContext(ctx, ins, reqID, 999999, 1, "k5")
	assert.Error(t, err, "variant_id must FK-resolve")

	_, err = db.ExecContext(ctx, `DELETE FROM tqm_sample_lab_result WHERE variant_id = $1`, variantID)
	require.NoError(t, err)
	assert.Equal(t, 2, count(ctx, t, db, `SELECT count(*) FROM tqm_sample_attachment WHERE variant_id IS NULL`), "deleting a variant keeps the file on the request")
	_, err = db.ExecContext(ctx, `DELETE FROM tqm_sample_request WHERE request_id = $1`, reqID)
	require.Error(t, err, "request still has a trial") // trial FK has no cascade
	_, err = db.ExecContext(ctx, `DELETE FROM tqm_sample_lab_trial WHERE trial_id = $1`, trialID)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `DELETE FROM tqm_sample_request WHERE request_id = $1`, reqID)
	require.NoError(t, err)
	assert.Equal(t, 0, count(ctx, t, db, `SELECT count(*) FROM tqm_sample_attachment`), "attachments cascade with the request")

	up, err := os.ReadFile("20261217031345_create_tqm_sample_attachment.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(up))
	require.NoError(t, err, "up is idempotent")

	require.NoError(t, m.DownTo(ctx, tqmSampleShipmentVer))
	assert.Equal(t, 0, count(ctx, t, db, tableQ))
	require.NoError(t, m.UpTo(ctx, tqmSampleAttachmentVer))
	assert.Equal(t, 1, count(ctx, t, db, tableQ))
}
