// Integration test for Product Master list search/filters and their parity with
// the lookup sync "filter" scope. LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/lookupsync"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

func TestCostProductMasterListSearchIntegration(t *testing.T) {
	f := newRMOverrideFixture(t)
	ctx := f.ctx
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := f.raw.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	var trigger string
	require.NoError(t, f.raw.QueryRowContext(ctx, `
		INSERT INTO mst_parameter (param_code, param_name, data_type, param_category, lookup_master_code, created_by)
		VALUES ('ZZLS_MC', 'ZZLS_MC', 'TEXT', 'INPUT', 'MACHINE', 'itest') RETURNING id`).Scan(&trigger))

	// Every product gets one syncable trigger so the lookup sync reader sees it.
	seed := func(code, shade, shadeName string, active bool) int64 {
		t.Helper()
		id := f.product(t, code, 0)
		exec(`UPDATE cost_product_master SET cpm_shade_code = NULLIF($2,''), cpm_shade_name = NULLIF($3,''),
			cpm_is_active = $4 WHERE cpm_product_sys_id = $1`, id, shade, shadeName, active)
		exec(`INSERT INTO cost_product_applicable_param (capp_product_sys_id, capp_param_id, capp_created_by)
			VALUES ($1, $2, 'itest')`, id, trigger)
		return id
	}
	head := func(product int64) int64 {
		t.Helper()
		var id int64
		require.NoError(t, f.raw.QueryRowContext(ctx, `INSERT INTO cost_route_head (crh_product_sys_id, crh_created_by)
			VALUES ($1, 'itest') RETURNING crh_head_id`, product).Scan(&id))
		return id
	}
	groupLine := func(headID, parent int64, level int, group string) {
		t.Helper()
		var seq int64
		require.NoError(t, f.raw.QueryRowContext(ctx, `
			INSERT INTO cost_route_seq (crs_head_id, crs_product_sys_id, crs_route_level, crs_route_seq, crs_created_by)
			VALUES ($1, $2, $3, 1, 'itest') RETURNING crs_seq_id`, headID, parent, level).Scan(&seq))
		exec(`INSERT INTO cost_route_rm (crm_seq_id, crm_parent_product_sys_id, crm_rm_type, crm_rm_group_code,
			crm_route_rm_ratio, crm_created_by) VALUES ($1, $2, 'GROUP', $3, 1, 'itest')`, seq, parent, group)
	}

	red := seed("ZZLS-1", "ZZSH-RED", "Zz Crimson", true)
	blue := seed("ZZLS-2", "ZZSH-BLU", "Zz Navy", true)
	off := seed("ZZLS-3", "ZZSH-RED", "", false)
	fg := seed("ZZLS-4", "", "", true)
	mid := seed("ZZLS-5", "", "", true)
	gone := seed("ZZLS-6", "", "", true)

	groupLine(head(red), red, 1, "ZZLS-G1")
	groupLine(head(blue), blue, 1, "ZZLS-G2")
	// mid is an intermediate inside fg's route and has no route of its own.
	groupLine(head(fg), mid, 2, "ZZLS-G3")
	goneHead := head(gone)
	groupLine(goneHead, gone, 1, "ZZLS-G1")
	exec(`UPDATE cost_route_head SET crh_deleted_at = now(), crh_deleted_by = 'itest' WHERE crh_head_id = $1`, goneHead)

	sync := postgres.NewLookupSyncRepository(postgres.NewDBFromSQL(f.raw))
	cases := map[string]struct {
		flt  lookupsync.ProductFilter
		want []int64
	}{
		"search shade code":  {lookupsync.ProductFilter{Search: "zzsh-blu"}, []int64{blue}},
		"search shade name":  {lookupsync.ProductFilter{Search: "zz crim"}, []int64{red}},
		"multi shade":        {lookupsync.ProductFilter{ShadeCodes: []string{"ZZSH-RED", "ZZSH-BLU", ""}}, []int64{red, blue, off}},
		"legacy plus multi":  {lookupsync.ProductFilter{ShadeCode: "ZZSH-BLU", ShadeCodes: []string{"ZZSH-RED"}}, []int64{red, blue, off}},
		"rm group own line":  {lookupsync.ProductFilter{RMGroupCodes: []string{"ZZLS-G1"}}, []int64{red}},
		"rm group multi":     {lookupsync.ProductFilter{RMGroupCodes: []string{"ZZLS-G1", "ZZLS-G2"}}, []int64{red, blue}},
		"rm group of nested": {lookupsync.ProductFilter{RMGroupCodes: []string{"ZZLS-G3"}}, nil},
		"combined": {lookupsync.ProductFilter{
			Search: "ZZLS-", ProductTypeIDs: []int32{f.typ}, ShadeCodes: []string{"ZZSH-RED"},
			RMGroupCodes: []string{"ZZLS-G1", "ZZLS-G2"}, ActiveFilter: "active",
		}, []int64{red}},
		"shade inactive": {lookupsync.ProductFilter{ShadeCodes: []string{"ZZSH-RED"}, ActiveFilter: "inactive"}, []int64{off}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			items, total, err := f.repo.List(ctx, costproductmaster.Filter{
				Search: c.flt.Search, ProductTypeIDs: c.flt.ProductTypeIDs, ShadeCode: c.flt.ShadeCode,
				ShadeCodes: c.flt.ShadeCodes, RMGroupCodes: c.flt.RMGroupCodes, ActiveFilter: c.flt.ActiveFilter,
			})
			require.NoError(t, err)
			var listed []int64
			for _, p := range items {
				listed = append(listed, p.ProductSysID())
			}
			slices.Sort(listed)
			assert.Equal(t, c.want, listed, "list")
			assert.EqualValues(t, len(c.want), total)

			flt := c.flt
			rows, err := sync.ListTriggerRows(ctx, lookupsync.Scope{Filter: &flt}, 0, 50)
			require.NoError(t, err)
			assert.Equal(t, c.want, pidsOf(rows), "lookup sync")
		})
	}
}
