// Migration round-trip test for 20261217031344 (TQM sample shipment). Local PostgreSQL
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

const tqmSampleShipmentVer uint64 = 20261217031344

func TestTqmSampleShipmentMigration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "tqm_sample_shipment_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), tqmSampleShipmentVer)
	require.NoError(t, m.UpTo(ctx, tqmSampleLabVer))

	const tablesQ = `SELECT count(*) FROM information_schema.tables WHERE table_name IN
		('tqm_sample_shipment','tqm_sample_shipment_item')`
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))

	require.NoError(t, m.UpTo(ctx, tqmSampleShipmentVer))
	assert.Equal(t, 2, count(ctx, t, db, tablesQ))

	var reqID, req2, shipID, variantID, adviceID int64
	const insReq = `INSERT INTO tqm_sample_request (type, customer_name, is_prospect, requester_user_id, requester_name)
		VALUES ($1, 'c', TRUE, 'u1', 'U') RETURNING request_id`
	require.NoError(t, db.QueryRowContext(ctx, insReq, "COLOR").Scan(&reqID))
	require.NoError(t, db.QueryRowContext(ctx, insReq, "SAMPLE").Scan(&req2))
	var supID, trialID int64
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_supplier (code, name) VALUES ('S1', 'Sup') RETURNING supplier_id`).Scan(&supID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_lab_trial (request_id, trial_no, supplier_id, sent_at, sent_by)
		VALUES ($1, 'T/1', $2, NOW(), 'u1') RETURNING trial_id`, reqID, supID).Scan(&trialID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_lab_result (trial_id, dev_no) VALUES ($1, 'D1') RETURNING variant_id`, trialID).Scan(&variantID))
	require.NoError(t, db.QueryRowContext(ctx, `INSERT INTO tqm_sample_advice_item (request_id, line_no, product_name)
		VALUES ($1, 1, 'p') RETURNING item_id`, req2).Scan(&adviceID))

	const insShip = `INSERT INTO tqm_sample_shipment (request_id, shipment_no, status, package_count, gross_weight_kg, rate_per_kg)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING shipment_id`
	require.NoError(t, db.QueryRowContext(ctx, insShip, reqID, "TQM/001/I/2027", "READY", nil, nil, nil).Scan(&shipID),
		"despatch columns may be NULL while READY")
	assert.Error(t, db.QueryRowContext(ctx, insShip, reqID, "TQM/002/I/2027", "READY", nil, nil, nil).Scan(new(int64)), "one shipment per request")
	assert.Error(t, db.QueryRowContext(ctx, insShip, req2, "TQM/001/I/2027", "READY", nil, nil, nil).Scan(new(int64)), "shipment_no UNIQUE")
	assert.Error(t, db.QueryRowContext(ctx, insShip, req2, nil, "SHIPPED", nil, nil, nil).Scan(new(int64)), "status CHECK")
	assert.Error(t, db.QueryRowContext(ctx, insShip, req2, nil, "READY", 0, nil, nil).Scan(new(int64)), "package_count CHECK")
	assert.Error(t, db.QueryRowContext(ctx, insShip, req2, nil, "READY", nil, 0, nil).Scan(new(int64)), "gross_weight CHECK > 0")
	assert.Error(t, db.QueryRowContext(ctx, insShip, req2, nil, "READY", nil, nil, -1).Scan(new(int64)), "rate CHECK >= 0")
	assert.Error(t, db.QueryRowContext(ctx, insShip, req2, nil, "READY", nil, "1234567890123", nil).Scan(new(int64)), "13-digit weight overflows NUMERIC(18,6)")
	assert.NoError(t, db.QueryRowContext(ctx, insShip, req2, nil, "READY", 1, "0.5", 0).Scan(new(int64)), "zero rate is allowed; SAMPLE has no number")

	const insItem = `INSERT INTO tqm_sample_shipment_item (shipment_id, variant_id, advice_item_id) VALUES ($1, $2, $3)`
	_, err = db.ExecContext(ctx, insItem, shipID, variantID, nil)
	assert.NoError(t, err)
	_, err = db.ExecContext(ctx, insItem, shipID, variantID, nil)
	assert.Error(t, err, "same variant twice")
	_, err = db.ExecContext(ctx, insItem, shipID, nil, nil)
	assert.Error(t, err, "exactly one ref: none")
	_, err = db.ExecContext(ctx, insItem, shipID, variantID, adviceID)
	assert.Error(t, err, "exactly one ref: both")
	_, err = db.ExecContext(ctx, insItem, shipID, nil, 999999)
	assert.Error(t, err, "advice_item_id must FK-resolve")

	up, err := os.ReadFile("20261217031344_create_tqm_sample_shipment.up.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(up))
	require.NoError(t, err, "up is idempotent")

	require.NoError(t, m.DownTo(ctx, tqmSampleLabVer))
	assert.Equal(t, 0, count(ctx, t, db, tablesQ))
	require.NoError(t, m.UpTo(ctx, tqmSampleShipmentVer))
	assert.Equal(t, 2, count(ctx, t, db, tablesQ))
}
