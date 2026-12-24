// Integration tests for CostProductMasterRepository.CopyParams and Delete. LOCAL PostgreSQL
// only, via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

type copyDeleteFixture struct{ *rmOverrideFixture }

func (f copyDeleteFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	_, err := f.raw.ExecContext(f.ctx, q, args...)
	require.NoError(t, err)
}

func (f copyDeleteFixture) id(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	var id int64
	require.NoError(t, f.raw.QueryRowContext(f.ctx, q, args...).Scan(&id))
	return id
}

func (f copyDeleteFixture) shaded(t *testing.T, code string, shade any) int64 {
	t.Helper()
	id := f.product(t, code, 0)
	f.exec(t, `UPDATE cost_product_master SET cpm_shade_code = $2 WHERE cpm_product_sys_id = $1`, id, shade)
	return id
}

// param makes sure the param exists (some are seeded by migrations).
func (f copyDeleteFixture) param(t *testing.T, code, dataType string) {
	t.Helper()
	f.exec(t, `INSERT INTO mst_parameter (param_code, param_name, data_type, param_category, created_by)
		SELECT $1::varchar, $1::varchar, $2, 'INPUT', 'itest'
		WHERE NOT EXISTS (SELECT 1 FROM mst_parameter WHERE param_code = $1::varchar)`, code, dataType)
}

func (f copyDeleteFixture) applicable(t *testing.T, product int64, code string, required bool, order int) {
	t.Helper()
	f.exec(t, `INSERT INTO cost_product_applicable_param
			(capp_product_sys_id, capp_param_id, capp_is_required, capp_display_order, capp_created_by)
		SELECT $1, id, $3, $4, 'itest' FROM mst_parameter WHERE param_code = $2`, product, code, required, order)
}

func (f copyDeleteFixture) value(t *testing.T, product int64, code string, num, text, flag, spin any) {
	t.Helper()
	f.exec(t, `INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_numeric,
			cpp_value_text, cpp_value_flag, cpp_value_mb_spin_id, cpp_filled_by, cpp_created_by)
		SELECT $1, id, $3, $4, $5, $6, 'itest', 'itest' FROM mst_parameter WHERE param_code = $2`,
		product, code, num, text, flag, spin)
}

// values maps param code to its value rendered as text, prefixed by the filled column.
func (f copyDeleteFixture) values(t *testing.T, product int64) map[string]string {
	t.Helper()
	rows, err := f.raw.QueryContext(f.ctx, `
		SELECT p.param_code, COALESCE('n:' || trim_scale(cpp_value_numeric), 't:' || cpp_value_text, 'f:' || cpp_value_flag)
		FROM cost_product_parameter JOIN mst_parameter p ON p.id = cpp_param_id
		WHERE cpp_product_sys_id = $1`, product)
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		require.NoError(t, rows.Scan(&k, &v))
		out[k] = v
	}
	require.NoError(t, rows.Err())
	return out
}

func (f copyDeleteFixture) route(t *testing.T, product int64, version int) (head, seq int64) {
	t.Helper()
	head = f.id(t, `INSERT INTO cost_route_head (crh_product_sys_id, crh_routing_status, crh_version, crh_created_by)
		VALUES ($1, 'DRAFT', $2, 'itest') RETURNING crh_head_id`, product, version)
	seq = f.id(t, `INSERT INTO cost_route_seq (crs_head_id, crs_product_sys_id, crs_route_level, crs_route_seq, crs_created_by)
		VALUES ($1, $2, 1, 1, 'itest') RETURNING crs_seq_id`, head, product)
	return head, seq
}

func (f copyDeleteFixture) rm(t *testing.T, seq, parent, rm int64) {
	t.Helper()
	f.exec(t, `INSERT INTO cost_route_rm (crm_seq_id, crm_parent_product_sys_id, crm_rm_product_sys_id, crm_rm_type,
		crm_route_rm_ratio, crm_created_by) VALUES ($1, $2, $3, 'PRODUCT', 1, 'itest')`, seq, parent, rm)
}

func (f copyDeleteFixture) count(t *testing.T, table, column string, id int64) int64 {
	t.Helper()
	return f.id(t, `SELECT count(*) FROM `+table+` WHERE `+column+` = $1`, id)
}

// spin inserts a minimal MB head + spin and returns the spin id.
func (f copyDeleteFixture) spin(t *testing.T) string {
	t.Helper()
	var id string
	require.NoError(t, f.raw.QueryRowContext(f.ctx, `
		WITH h AS (INSERT INTO mst_mb_head (mbh_mb_costing, created_by) VALUES ('ZZCP', 'itest') RETURNING mbh_id)
		INSERT INTO mst_mb_spin (mbs_mbh_id, mbs_mgt_name, created_by) SELECT mbh_id, 'ZZCP', 'itest' FROM h
		RETURNING mbs_id`).Scan(&id))
	return id
}

func TestCostProductMasterCopyParamsIntegration(t *testing.T) {
	f := copyDeleteFixture{newRMOverrideFixture(t)}
	for code, dt := range map[string]string{
		"ORION_ITEM": "TEXT", "COSTING_LINK": "TEXT", "MB_SP_CODE": "TEXT", "MB_RATE_MKT": "NUMBER",
		"ZZCP_NUM": "NUMBER", "ZZCP_FLAG": "BOOLEAN", "ZZCP_OWN": "TEXT",
	} {
		f.param(t, code, dt)
	}
	src := f.shaded(t, "ZZCP-SRC", " st01 ")
	for i, code := range []string{"ORION_ITEM", "MB_SP_CODE", "MB_RATE_MKT", "ZZCP_NUM", "ZZCP_FLAG"} {
		f.applicable(t, src, code, true, i+1)
	}
	f.value(t, src, "ORION_ITEM", nil, "SRC-ITEM", nil, nil)
	f.value(t, src, "COSTING_LINK", nil, "SRC-ITEM-ST01-M1", nil, nil)
	spinID := f.spin(t)
	f.value(t, src, "MB_SP_CODE", nil, "SPIN1", nil, spinID)
	f.value(t, src, "MB_RATE_MKT", 9.5, nil, nil, nil)
	f.value(t, src, "ZZCP_NUM", 12.5, nil, nil, nil)
	f.value(t, src, "ZZCP_FLAG", nil, nil, true, nil)

	copyTo := func(t *testing.T, target int64) (costproductmaster.CopyParamsOutput, error) {
		t.Helper()
		return f.repo.CopyParams(f.ctx, costproductmaster.CopyParamsInput{
			ProductSysID: target, SourceProductSysID: src, ActorUserID: "copier",
		})
	}

	t.Run("same shade overwrites, keeps target-only params and item code", func(t *testing.T) {
		dst := f.shaded(t, "ZZCP-SAME", "ST01")
		f.applicable(t, dst, "ZZCP_NUM", false, 99)
		f.applicable(t, dst, "ZZCP_OWN", false, 7)
		f.value(t, dst, "ORION_ITEM", nil, "DST-ITEM", nil, nil)
		f.value(t, dst, "ZZCP_NUM", nil, "was text", nil, nil) // other data type
		f.value(t, dst, "ZZCP_OWN", nil, "keep", nil, nil)

		out, err := copyTo(t, dst)
		require.NoError(t, err)
		assert.Equal(t, costproductmaster.CopyParamsOutput{
			ApplicableCount: 5, ValueCount: 4, SkippedParamCodes: []string{"COSTING_LINK", "ORION_ITEM"},
		}, out)
		assert.Equal(t, map[string]string{
			"ORION_ITEM": "t:DST-ITEM", "MB_SP_CODE": "t:SPIN1", "MB_RATE_MKT": "n:9.5",
			"ZZCP_NUM": "n:12.5", "ZZCP_FLAG": "f:true", "ZZCP_OWN": "t:keep",
		}, f.values(t, dst))
		assert.Equal(t, int64(6), f.count(t, "cost_product_applicable_param", "capp_product_sys_id", dst))

		var spin sql.NullString
		require.NoError(t, f.raw.QueryRowContext(f.ctx, `SELECT cpp_value_mb_spin_id FROM cost_product_parameter
			JOIN mst_parameter p ON p.id = cpp_param_id WHERE cpp_product_sys_id = $1 AND p.param_code = 'MB_SP_CODE'`,
			dst).Scan(&spin))
		assert.Equal(t, spinID, spin.String)
		var required bool
		var order int
		require.NoError(t, f.raw.QueryRowContext(f.ctx, `SELECT capp_is_required, capp_display_order
			FROM cost_product_applicable_param JOIN mst_parameter p ON p.id = capp_param_id
			WHERE capp_product_sys_id = $1 AND p.param_code = 'ZZCP_NUM'`, dst).Scan(&required, &order))
		assert.True(t, required)
		assert.Equal(t, 4, order)
	})

	t.Run("different or empty shade skips MB source values", func(t *testing.T) {
		for code, shade := range map[string]any{"ZZCP-DIFF": "ST02", "ZZCP-NULL": nil} {
			dst := f.shaded(t, code, shade)
			out, err := copyTo(t, dst)
			require.NoError(t, err)
			assert.Equal(t, costproductmaster.CopyParamsOutput{
				ApplicableCount: 5, ValueCount: 2, SkippedParamCodes: []string{"COSTING_LINK", "MB_RATE_MKT", "MB_SP_CODE", "ORION_ITEM"},
			}, out)
			assert.Equal(t, map[string]string{"ZZCP_NUM": "n:12.5", "ZZCP_FLAG": "f:true"}, f.values(t, dst))
		}
	})

	t.Run("refusals", func(t *testing.T) {
		inactive, locked, mb := f.product(t, "ZZCP-INACT", 0), f.product(t, "ZZCP-LOCK", 0), f.product(t, "ZZCP-MB", 0)
		f.exec(t, `UPDATE cost_product_master SET cpm_is_active = FALSE WHERE cpm_product_sys_id = $1`, inactive)
		f.exec(t, `UPDATE cost_product_master SET cpm_is_locked = TRUE WHERE cpm_product_sys_id = $1`, locked)
		f.exec(t, `UPDATE cost_product_master SET cpm_product_type_id =
			(SELECT cpt_type_id FROM cost_product_type WHERE cpt_type_code = 'MB') WHERE cpm_product_sys_id = $1`, mb)
		for target, want := range map[int64]error{
			inactive: costproductmaster.ErrInactive, locked: costproductmaster.ErrLocked,
			mb: costproductmaster.ErrMBProductNotSupported, 999999999: costproductmaster.ErrNotFound,
		} {
			_, err := copyTo(t, target)
			require.ErrorIs(t, err, want)
		}
		_, err := f.repo.CopyParams(f.ctx, costproductmaster.CopyParamsInput{ProductSysID: src, SourceProductSysID: mb})
		require.ErrorIs(t, err, costproductmaster.ErrMBProductNotSupported)
		_, err = f.repo.CopyParams(f.ctx, costproductmaster.CopyParamsInput{ProductSysID: src, SourceProductSysID: 999999999})
		require.ErrorIs(t, err, costproductmaster.ErrNotFound)

		require.ErrorIs(t, f.repo.Delete(f.ctx, locked), costproductmaster.ErrLocked)
		require.ErrorIs(t, f.repo.Delete(f.ctx, mb), costproductmaster.ErrMBProductNotSupported)
		require.ErrorIs(t, f.repo.Delete(f.ctx, 999999999), costproductmaster.ErrNotFound)
	})
}

func TestCostProductMasterDeleteIntegration(t *testing.T) {
	f := copyDeleteFixture{newRMOverrideFixture(t)}
	f.param(t, "ZZCP_NUM", "NUMBER")

	t.Run("fresh product goes with all of its own data", func(t *testing.T) {
		p, poy := f.product(t, "ZZDEL-OK", 0), f.product(t, "ZZDEL-POY", 0)
		f.applicable(t, p, "ZZCP_NUM", true, 1)
		f.value(t, p, "ZZCP_NUM", 1, nil, nil, nil)
		f.upsert(t, costproductmaster.RMDenierOverrideInput{
			ProductSysID: p, RMType: "PRODUCT", RMProductSysID: poy, Denier: 75, Reason: "r", ActorUserID: "u",
		}, false)
		f.exec(t, `INSERT INTO cost_product_level_assignment (cpla_product_sys_id, cpla_route_level, cpla_created_by, cpla_updated_by)
			VALUES ($1, 1, 'itest', 'itest')`, p)
		oldHead, _ := f.route(t, p, 1) // a second, soft-deleted head
		f.exec(t, `UPDATE cost_route_head SET crh_deleted_at = NOW() WHERE crh_head_id = $1`, oldHead)
		head, seq := f.route(t, p, 2)
		f.rm(t, seq, p, poy)
		// An upstream stage of its own route.
		f.exec(t, `INSERT INTO cost_route_seq (crs_head_id, crs_product_sys_id, crs_route_level, crs_route_seq, crs_created_by)
			VALUES ($1, $2, 2, 1, 'itest')`, head, poy)

		// The upstream product is refused while the route exists, and freed once it is gone.
		require.ErrorIs(t, f.repo.Delete(f.ctx, poy), costproductmaster.ErrInUse)
		require.NoError(t, f.repo.Delete(f.ctx, p))
		for table, col := range map[string]string{
			"cost_product_master": "cpm_product_sys_id", "cost_product_applicable_param": "capp_product_sys_id",
			"cost_product_parameter": "cpp_product_sys_id", "cost_product_rm_denier_override": "cpdo_product_sys_id",
			"cost_product_level_assignment": "cpla_product_sys_id", "cost_route_head": "crh_product_sys_id",
			"cost_route_rm": "crm_parent_product_sys_id",
		} {
			assert.Zero(t, f.count(t, table, col, p), table)
		}
		assert.Zero(t, f.count(t, "cost_route_seq", "crs_head_id", head))
		require.NoError(t, f.repo.Delete(f.ctx, poy))
	})

	refused := func(t *testing.T, product int64, reason string) {
		t.Helper()
		err := f.repo.Delete(f.ctx, product)
		require.ErrorIs(t, err, costproductmaster.ErrInUse)
		assert.ErrorContains(t, err, reason)
		assert.Equal(t, int64(1), f.count(t, "cost_product_master", "cpm_product_sys_id", product))
	}

	t.Run("refused when RM or stage in another route", func(t *testing.T) {
		fg, rm, stage := f.product(t, "ZZDEL-FG", 0), f.product(t, "ZZDEL-RM", 0), f.product(t, "ZZDEL-ST", 0)
		head, seq := f.route(t, fg, 1)
		f.rm(t, seq, fg, rm)
		f.exec(t, `INSERT INTO cost_route_seq (crs_head_id, crs_product_sys_id, crs_route_level, crs_route_seq, crs_created_by)
			VALUES ($1, $2, 2, 1, 'itest')`, head, stage)
		ownHead, _ := f.route(t, rm, 1)
		refused(t, rm, "route of another product")
		refused(t, stage, "route of another product")
		assert.Equal(t, int64(1), f.count(t, "cost_route_head", "crh_head_id", ownHead), "own route kept on refusal")
	})

	t.Run("refused when RM of another product's denier override", func(t *testing.T) {
		owner, rm := f.product(t, "ZZDEL-OW", 0), f.product(t, "ZZDEL-ORM", 0)
		f.upsert(t, costproductmaster.RMDenierOverrideInput{
			ProductSysID: owner, RMType: "PRODUCT", RMProductSysID: rm, Denier: 75, Reason: "r", ActorUserID: "u",
		}, false)
		refused(t, rm, "denier override")
		assert.Len(t, f.overrideMap(t, owner), 1)
	})

	t.Run("refused when it has cost results", func(t *testing.T) {
		p := f.product(t, "ZZDEL-COST", 0)
		head, _ := f.route(t, p, 1)
		f.exec(t, `INSERT INTO cst_product_cost (cpc_product_sys_id, cpc_period, cpc_calculation_type, cpc_route_head_id,
			cpc_version, cpc_cost_per_unit, cpc_currency_code, cpc_status, cpc_calculated_by)
			VALUES ($1, '202612', 'ACTUAL', $2, 1, 1, 'USD', 'CALCULATED', 'itest')`, p, head)
		refused(t, p, "cost results")
	})

	// These FKs are ON DELETE SET NULL, so Postgres alone would let the delete through.
	t.Run("refused when linked to an MB recipe and spin", func(t *testing.T) {
		p := f.product(t, "ZZDEL-MB", 0)
		spinID := f.spin(t)
		f.exec(t, `UPDATE mst_mb_spin SET mbs_cost_product_id = $2 WHERE mbs_id = $1`, spinID, p)
		f.exec(t, `UPDATE mst_mb_head SET mbh_cost_product_id = $2
			WHERE mbh_id = (SELECT mbs_mbh_id FROM mst_mb_spin WHERE mbs_id = $1)`, spinID, p)
		refused(t, p, "it is linked to an MB recipe; it is linked to an MB spin")
	})

	t.Run("an unforeseen FK reference is reported as in use", func(t *testing.T) {
		p := f.product(t, "ZZDEL-FK", 0)
		f.exec(t, `CREATE TABLE zz_new_ref (pid BIGINT REFERENCES cost_product_master(cpm_product_sys_id))`)
		f.exec(t, `INSERT INTO zz_new_ref VALUES ($1)`, p)
		refused(t, p, "still referenced")
	})
}
