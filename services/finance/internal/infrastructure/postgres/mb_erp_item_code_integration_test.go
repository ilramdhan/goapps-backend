// Integration test: MB autogen insert + head->product cascade fill cpm_erp_item_code from the
// head's CMB orion code (fill-empty only, never duplicating another active product's code).
// LOCAL PostgreSQL only via pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

func TestMBProductErpItemCodeIntegration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "mb_erp_item_code_it", "")
	mig, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, mig.Up(ctx))
	db := NewDBFromSQL(raw)

	var typeID int32
	require.NoError(t, raw.QueryRowContext(ctx, `SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code='MB' AND cpt_is_active`).Scan(&typeID))

	head := func(name string, orion *string) *mbhead.Entity {
		e, err := mbhead.New(mbhead.NewParams{MBCosting: name, CreatedBy: "it", OrionItemCode: orion})
		require.NoError(t, err)
		return e
	}
	str := func(s string) *string { return &s }
	insert := func(e *mbhead.Entity) int64 {
		var id int64
		require.NoError(t, db.Transaction(ctx, func(tx *sql.Tx) error {
			var err error
			id, err = mbInsertCostProductMaster(ctx, tx, typeID, e, "it")
			return err
		}))
		return id
	}
	erp := func(id int64) sql.NullString {
		var s sql.NullString
		require.NoError(t, raw.QueryRowContext(ctx, `SELECT cpm_erp_item_code FROM cost_product_master WHERE cpm_product_sys_id=$1`, id).Scan(&s))
		return s
	}
	cascade := func(id int64, e *mbhead.Entity) {
		require.NoError(t, db.Transaction(ctx, func(tx *sql.Tx) error {
			return cascadeHeadToCostProductTx(ctx, tx, e, id, "it")
		}))
	}

	t.Run("autogen fills CMB code (trimmed, upper)", func(t *testing.T) {
		require.Equal(t, "CMB0001", erp(insert(head("IT-A", str(" cmb0001 ")))).String)
	})
	t.Run("code held by another active product stays NULL", func(t *testing.T) {
		require.False(t, erp(insert(head("IT-B", str("CMB0001")))).Valid)
	})
	t.Run("no orion or non-CMB stays NULL", func(t *testing.T) {
		require.False(t, erp(insert(head("IT-C", nil))).Valid)
		require.False(t, erp(insert(head("IT-D", str("POY0001")))).Valid)
	})
	t.Run("cascade fills NULL, keeps existing, skips duplicates", func(t *testing.T) {
		id := insert(head("IT-E", nil))
		cascade(id, head("IT-E", str("CMB0002")))
		require.Equal(t, "CMB0002", erp(id).String)
		cascade(id, head("IT-E", str("CMB0003")))
		require.Equal(t, "CMB0002", erp(id).String, "non-NULL value must not be overwritten")

		id2 := insert(head("IT-F", nil))
		cascade(id2, head("IT-F", str("CMB0002"))) // held by id
		require.False(t, erp(id2).Valid)
		cascade(id2, head("IT-F", nil))
		require.False(t, erp(id2).Valid)
	})
}
