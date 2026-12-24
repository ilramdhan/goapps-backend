// Integration test: Cost Result and route list resolve and search the Item
// Code from the ORION_ITEM param. LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/costcalc"
	domain "github.com/mutugading/goapps-backend/services/finance/internal/domain/costcalc"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costroute"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

func TestOrionItemDisplayAndSearchIntegration(t *testing.T) {
	f := newRMOverrideFixture(t)
	ctx := f.ctx
	const period = "202611"
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := f.raw.ExecContext(ctx, q, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO cost_erp_item (cei_item_code, cei_item_name) VALUES
		('ZZOLD-1', 'ZZ old name'), ('ZZNEW-1', 'ZZ fresh name'), ('ZZOLD-2', 'ZZ header name'), ('ZZOLD-5', 'ZZ kept name')`)
	seed := func(code, header, param string) int64 {
		t.Helper()
		id := f.product(t, code, 0)
		exec(`UPDATE cost_product_master SET cpm_erp_item_code = NULLIF($2, '') WHERE cpm_product_sys_id = $1`, id, header)
		if param != "" {
			exec(`INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_filled_by, cpp_created_by)
				SELECT $1, id, $2, 'itest', 'itest' FROM mst_parameter WHERE param_code = 'ORION_ITEM' AND deleted_at IS NULL`, id, param)
		}
		var head int64
		require.NoError(t, f.raw.QueryRowContext(ctx, `INSERT INTO cost_route_head
			(crh_product_sys_id, crh_routing_status, crh_version, crh_created_by, crh_updated_by)
			VALUES ($1, 'DRAFT', 1, 'itest', 'itest') RETURNING crh_head_id`, id).Scan(&head))
		exec(`INSERT INTO cst_product_cost (cpc_product_sys_id, cpc_period, cpc_calculation_type, cpc_route_head_id,
				cpc_version, cpc_cost_per_unit, cpc_total_cost, cpc_status, cpc_calculated_by, cpc_calculated_at)
			VALUES ($1, $2, 'ACTUAL', $3, 1, 1, 1, 'CALCULATED', 'itest', NOW())`, id, period, head)
		return id
	}

	type product struct {
		id   int64
		want string
	}
	set := product{seed("ZZCR-SET", "ZZOLD-1", " ZZNEW-1 "), "ZZNEW-1"}
	none := product{seed("ZZCR-NONE", "ZZOLD-2", ""), "ZZOLD-2"}
	blank := product{seed("ZZCR-BLANK", "ZZOLD-3", "   "), "ZZOLD-3"}
	require.NoError(t, f.raw.QueryRowContext(ctx, `
		INSERT INTO cost_product_type (cpt_type_code, cpt_type_name) VALUES ('MB', 'Masterbatch')
		ON CONFLICT (cpt_type_code) DO UPDATE SET cpt_type_name = cost_product_type.cpt_type_name
		RETURNING cpt_type_id`).Scan(&f.typ))
	mb := product{seed("ZZCR-MB", "ZZOLD-4", ""), "ZZOLD-4"}
	noName := product{seed("ZZCR-NONAME", "ZZOLD-5", "ZZNEW-5"), "ZZNEW-5"}
	all := []product{set, none, blank, mb, noName}

	db := postgres.NewDBFromSQL(f.raw)
	results := postgres.NewCostResultRepository(db)
	routes := postgres.NewCostRouteRepository(db)
	loader := costcalc.NewProductLoader(f.raw)

	items, _, _, err := results.ListResults(ctx, domain.ResultListFilter{Period: period, Search: "ZZCR-"})
	require.NoError(t, err)
	require.Len(t, items, len(all))
	got, names := map[int64]string{}, map[int64]string{}
	for _, it := range items {
		got[it.ProductSysID] = it.ItemCode
		names[it.ProductSysID] = it.ItemName
	}
	for _, p := range all {
		assert.Equal(t, p.want, got[p.id])
	}
	assert.Equal(t, "ZZ fresh name", names[set.id], "name follows the param code")
	assert.Equal(t, "ZZ header name", names[none.id])
	assert.Equal(t, "ZZ kept name", names[noName.id], "header name when the param code has none")
	// Detail and breakdown source; the param needs no applicable-param row.
	loaded, err := loader.LoadProducts(ctx, []int64{set.id, none.id, blank.id, mb.id})
	require.NoError(t, err)
	assert.Equal(t, "ZZNEW-1", loaded[set.id].ItemCode())
	for _, p := range []product{none, blank, mb} {
		assert.Empty(t, loaded[p.id].ItemCode())
		assert.Equal(t, p.want, loaded[p.id].ErpItemCode())
	}

	for search, want := range map[string][]int64{
		"zznew-1": {set.id}, "ZZOLD-1": {set.id}, "ZZOLD-4": {mb.id}, "zz-none": {},
		"ZZOLD": {set.id, none.id, blank.id, mb.id, noName.id},
	} {
		t.Run(search, func(t *testing.T) {
			filter := domain.ResultListFilter{Period: period, Search: search}
			rows, _, _, err := results.ListResults(ctx, filter)
			require.NoError(t, err)
			listed := []int64{}
			for _, r := range rows {
				listed = append(listed, r.ProductSysID)
			}
			assert.ElementsMatch(t, want, listed)
			ids, err := results.ListProductSysIDs(ctx, filter)
			require.NoError(t, err)
			assert.Equal(t, listed, ids, "export scope")

			heads, total, err := routes.ListHeads(ctx, costroute.Filter{Search: search})
			require.NoError(t, err)
			routed := []int64{}
			for _, h := range heads {
				routed = append(routed, h.ProductSysID)
			}
			assert.ElementsMatch(t, want, routed)
			assert.EqualValues(t, len(want), total)
		})
	}

	// The displayed name is searchable with the same scope for list and export.
	byName := domain.ResultListFilter{Period: period, Search: "zz fresh"}
	named, _, _, err := results.ListResults(ctx, byName)
	require.NoError(t, err)
	require.Len(t, named, 1)
	ids, err := results.ListProductSysIDs(ctx, byName)
	require.NoError(t, err)
	assert.Equal(t, []int64{set.id}, ids)

	// Bulk verify moves exactly the listed non-MB row.
	out, err := results.BulkTransitionByFilter(ctx, domain.ResultListFilter{Period: period, Search: "ZZNEW-1"}, "CALCULATED", "VERIFIED", "itest", 10)
	require.NoError(t, err)
	assert.EqualValues(t, 1, out.OK)
	var moved int64
	require.NoError(t, f.raw.QueryRowContext(ctx, `SELECT cpc_product_sys_id FROM cst_product_cost WHERE cpc_status = 'VERIFIED'`).Scan(&moved))
	assert.Equal(t, set.id, moved)

	// ListAll (exports) is not capped at List's 200-row page.
	for i := range 201 {
		f.product(t, fmt.Sprintf("ZZCAP-%03d", i), 0)
	}
	capped, err := f.repo.ListAll(ctx, costproductmaster.Filter{Search: "ZZCAP-"})
	require.NoError(t, err)
	assert.Len(t, capped, 201)
}
