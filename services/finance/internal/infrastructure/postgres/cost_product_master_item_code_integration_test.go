// Integration test for the display item code (ORION_ITEM param, MB header
// fallback) on the product master repository. LOCAL PostgreSQL only, via
// internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

func TestCostProductMasterItemCodeIntegration(t *testing.T) {
	f := newRMOverrideFixture(t)
	ctx := f.ctx

	seed := func(code, header, param string) int64 {
		t.Helper()
		id := f.product(t, code, 0)
		_, err := f.raw.ExecContext(ctx, `UPDATE cost_product_master SET cpm_erp_item_code = NULLIF($2, '')
			WHERE cpm_product_sys_id = $1`, id, header)
		require.NoError(t, err)
		if param != "" {
			res, err := f.raw.ExecContext(ctx, `
				INSERT INTO cost_product_parameter (cpp_product_sys_id, cpp_param_id, cpp_value_text, cpp_filled_by, cpp_created_by)
				SELECT $1, id, $2, 'itest', 'itest' FROM mst_parameter WHERE param_code = 'ORION_ITEM' AND deleted_at IS NULL`, id, param)
			require.NoError(t, err)
			n, err := res.RowsAffected()
			require.NoError(t, err)
			require.EqualValues(t, 1, n, "ORION_ITEM must be seeded by the migrations")
		}
		return id
	}

	param := seed("ZZIC-PARAM", "ZZHDR-1", " ZZPRM-1 ")
	seed("ZZIC-NONE", "ZZHDR-2", "")
	seed("ZZIC-BLANK", "ZZHDR-3", "   ")

	require.NoError(t, f.raw.QueryRowContext(ctx, `
		INSERT INTO cost_product_type (cpt_type_code, cpt_type_name) VALUES ('MB', 'Masterbatch')
		ON CONFLICT (cpt_type_code) DO UPDATE SET cpt_type_name = cost_product_type.cpt_type_name
		RETURNING cpt_type_id`).Scan(&f.typ))
	seed("ZZIC-MBHDR", "ZZHDR-4", "")
	seed("ZZIC-MBPRM", "ZZHDR-5", "ZZPRM-5")
	seed("ZZIC-MBNONE", "", "")

	want := map[string]string{
		"ZZIC-PARAM": "ZZPRM-1", "ZZIC-NONE": "", "ZZIC-BLANK": "",
		"ZZIC-MBHDR": "ZZHDR-4", "ZZIC-MBPRM": "ZZPRM-5", "ZZIC-MBNONE": "",
	}
	items, total, err := f.repo.List(ctx, costproductmaster.Filter{Search: "ZZIC-"})
	require.NoError(t, err)
	require.EqualValues(t, len(want), total)
	for _, p := range items {
		assert.Equal(t, want[p.ProductCode()], p.ItemCode(), "List %s", p.ProductCode())
	}
	for code, w := range want {
		p, err := f.repo.GetByCode(ctx, code)
		require.NoError(t, err)
		assert.Equal(t, w, p.ItemCode(), "GetByCode %s", code)
	}

	// Search matches the param value, and still matches the header.
	for _, search := range []string{"zzprm-1", "zzhdr-1"} {
		items, total, err = f.repo.List(ctx, costproductmaster.Filter{Search: search})
		require.NoError(t, err)
		require.EqualValues(t, 1, total, search)
		assert.Equal(t, "ZZIC-PARAM", items[0].ProductCode())
	}

	// Read then Update must not write the param value into the header.
	p, err := f.repo.GetBySysID(ctx, param)
	require.NoError(t, err)
	assert.Equal(t, "ZZPRM-1", p.ItemCode())
	assert.Equal(t, "ZZHDR-1", p.ErpItemCode())
	require.NoError(t, p.Update("renamed", "", "AX", "", "", "", "", "itest"))
	require.NoError(t, f.repo.Update(ctx, p))
	var header string
	require.NoError(t, f.raw.QueryRowContext(ctx,
		`SELECT cpm_erp_item_code FROM cost_product_master WHERE cpm_product_sys_id = $1`, param).Scan(&header))
	assert.Equal(t, "ZZHDR-1", header)
}
