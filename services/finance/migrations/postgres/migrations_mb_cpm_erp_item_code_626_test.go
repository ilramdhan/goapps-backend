// Migration round-trip test for 000626 (backfill cpm_erp_item_code for MB products).
// Local PostgreSQL only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func TestMBCpmErpItemCode626Migration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	const ver uint64 = 626
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	db := srv.CreateDatabase(t, "mb_cpm_erp_item_code_626_roundtrip", "")
	m, err := pgcontainer.NewMigrator(ctx, db, migDir)
	require.NoError(t, err)
	require.GreaterOrEqual(t, m.Latest(), ver)
	require.NoError(t, m.UpTo(ctx, ver-1))

	// products 9261..9267; 9266 = other active product already holding CMB0000004; 9267 = existing code 'X'
	mustExec(ctx, t, db, `INSERT INTO cost_product_master (cpm_product_sys_id, cpm_product_code, cpm_product_type_id, cpm_product_name, cpm_erp_item_code, cpm_is_active, cpm_created_by, cpm_updated_by)
		SELECT v.sid, 'T626-' || v.sid, (SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'POY'), 't626', v.code, TRUE, 't626', 't626'
		FROM (VALUES (9261, NULL), (9262, NULL), (9263, NULL), (9264, NULL), (9265, NULL), (9266, 'CMB0000004'), (9267, 'X'), (9268, NULL)) v(sid, code)`)
	mustExec(ctx, t, db, `INSERT INTO mst_mb_head (mbh_mb_costing, mbh_orion_item_code, mbh_is_active, mbh_cost_product_id, created_by)
		VALUES ('T626-A', 'CMB0000001', TRUE, 9261, 't626'),
		       ('T626-B', 'CMB0000002', FALSE, 9262, 't626'),
		       ('T626-C1', 'CMB0000003', TRUE, 9263, 't626'),
		       ('T626-C2', 'CMB0000003', TRUE, 9264, 't626'),
		       ('T626-D', 'CMB0000004', TRUE, 9265, 't626'),
		       ('T626-E', 'CMB0000005', TRUE, 9267, 't626'),
		       ('T626-F', 'XYZ0000006', TRUE, 9268, 't626')`)

	code := func(sid int) (s *string) {
		require.NoError(t, db.QueryRowContext(ctx, `SELECT cpm_erp_item_code FROM cost_product_master WHERE cpm_product_sys_id=$1`, sid).Scan(&s))
		return s
	}
	bakExists := func() int {
		return count(ctx, t, db, `SELECT count(*) FROM information_schema.tables WHERE table_name='bak_000626_cpm_erp_item_code'`)
	}
	assertAfterUp := func() {
		if c := code(9261); assert.NotNil(t, c) {
			assert.Equal(t, "CMB0000001", *c)
		}
		for _, sid := range []int{9262, 9263, 9264, 9265, 9268} {
			assert.Nil(t, code(sid), "product %d must stay NULL", sid)
		}
		if c := code(9266); assert.NotNil(t, c) {
			assert.Equal(t, "CMB0000004", *c)
		}
		if c := code(9267); assert.NotNil(t, c) {
			assert.Equal(t, "X", *c)
		}
	}

	require.NoError(t, m.UpTo(ctx, ver))
	assertAfterUp()
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM bak_000626_cpm_erp_item_code`))

	// Idempotent: re-running the up script fills nothing new.
	sqlUp, err := os.ReadFile(migDir + "/000626_backfill_mb_cpm_erp_item_code.up.sql")
	require.NoError(t, err)
	mustExec(ctx, t, db, string(sqlUp))
	assertAfterUp()
	assert.Equal(t, 1, count(ctx, t, db, `SELECT count(*) FROM bak_000626_cpm_erp_item_code`))

	require.NoError(t, m.DownTo(ctx, ver-1))
	assert.Nil(t, code(9261))
	for _, sid := range []int{9262, 9263, 9264, 9265, 9268} {
		assert.Nil(t, code(sid))
	}
	if c := code(9266); assert.NotNil(t, c) {
		assert.Equal(t, "CMB0000004", *c)
	}
	if c := code(9267); assert.NotNil(t, c) {
		assert.Equal(t, "X", *c)
	}
	assert.Equal(t, 0, bakExists())
}
