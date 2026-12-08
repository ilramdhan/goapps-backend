// Integration test for ErpStdCostRepository.ListDetail (std rows + backtest
// line + demand qty, SQL filters and paging). LOCAL throwaway PostgreSQL only,
// via internal/testutil/pgcontainer. Skipped unless INTEGRATION_TEST=true.
package postgres_test

import (
	"context"
	"testing"

	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/erpintegration"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

func TestErpStdCostListDetailIntegration(t *testing.T) {
	ctx := context.Background()
	f := newErpBatchFixture(ctx, t)
	repo := postgres.NewErpStdCostRepository(f.db)
	id := insertBatch(ctx, t, f.raw, "202612", 1, "DERIVED")
	other := insertBatch(ctx, t, f.raw, "202610", 1, "DERIVED")

	// 6 rows: YRN000000..YRN000002 x grades AX (GOAPPS_AX) / B (GOAPPS_DERIVED), shade S1.
	rows := erpStdRows(6, "")
	_, err := repo.Replace(ctx, id, "202612", rows)
	require.NoError(t, err)
	_, err = repo.Replace(ctx, other, "202610", erpStdRows(2, ""))
	require.NoError(t, err)

	d := func(s string) decimal.NullDecimal { return decimal.NewNullDecimal(decimal.RequireFromString(s)) }
	require.NoError(t, postgres.NewErpBacktestReportRepository(f.db).Replace(ctx, id, "202612", erpintegration.BacktestReport{
		Lines: []erpintegration.BacktestLine{
			{Key: erpintegration.ErpKey{ItemCode: "YRN000000", GradeCode: "AX", ShadeCode: "S1"}, Class: erpintegration.BacktestMatch,
				GoApps: d("0"), Legacy: d("0")},
			{Key: erpintegration.ErpKey{ItemCode: "YRN000001", GradeCode: "B", ShadeCode: "S1"}, Class: erpintegration.BacktestDiff,
				GoApps: d("3.00111"), Legacy: d("3"), Delta: d("0.00111"), DeltaPct: d("0.037")},
			{Key: erpintegration.ErpKey{ItemCode: "ZZZ", GradeCode: "A", ShadeCode: "S1"}, Class: erpintegration.BacktestOnlyLegacy, Legacy: d("9")},
		},
	}))
	// Demand: two txn codes on one key (padded codes must still join), one on another batch.
	_, err = f.raw.ExecContext(ctx, `
		INSERT INTO cst_erp_adj_demand (ced_batch_id, ced_period, ced_txn_code, ced_item_kind, ced_item_code,
		       ced_grade_code, ced_shade_code, ced_item_count, ced_rate_variants, ced_qty_kg, ced_approved_items, ced_posted_items)
		VALUES ($1, '202612', 'INV_ADJ', 'YARN', 'YRN000000 ', 'AX', 'S1', 1, 1, 1.5, 0, 0),
		       ($1, '202612', 'MB_ADJ',  'YARN', 'YRN000000', ' AX', 'S1 ', 1, 1, 2.25, 0, 0),
		       ($2, '202610', 'INV_ADJ', 'YARN', 'YRN000000', 'AX', 'S1', 1, 1, 100, 0, 0)`, id, other)
	require.NoError(t, err)

	list := func(t *testing.T, flt erpintegration.StdDetailFilter) ([]erpintegration.StdDetailRow, int) {
		t.Helper()
		flt.BatchID = id
		if flt.Limit == 0 {
			flt.Limit = 20
		}
		got, total, err := repo.ListDetail(ctx, flt)
		require.NoError(t, err)
		return got, total
	}

	t.Run("join_and_order", func(t *testing.T) {
		got, total := list(t, erpintegration.StdDetailFilter{})
		require.Equal(t, 6, total, "ONLY_LEGACY keys and other batches never appear")
		require.Len(t, got, 6)
		var keys []string
		for _, g := range got {
			keys = append(keys, g.Key.String())
			assert.Positive(t, g.ID)
		}
		assert.Equal(t, []string{rows[0].Key.String(), rows[1].Key.String(), rows[2].Key.String(),
			rows[3].Key.String(), rows[4].Key.String(), rows[5].Key.String()}, keys, "item, shade, grade order")

		m := got[0] // YRN000000/AX/S1
		assert.Equal(t, "MATCH", m.BacktestClass)
		assert.True(t, m.QtyKg.Decimal.Equal(decimal.RequireFromString("3.75")), "summed over txn codes, keys trimmed")
		assert.Equal(t, "Yarn YRN000000", m.ItemName)
		assert.True(t, m.StdCost.Valid)
		assert.NotNil(t, m.AxCostSysID)

		diff := got[3] // YRN000001/B/S1
		assert.Equal(t, "DIFF", diff.BacktestClass)
		assert.True(t, diff.LegacyRate.Decimal.Equal(decimal.RequireFromString("3")))
		assert.True(t, diff.LegacyDelta.Decimal.Equal(decimal.RequireFromString("0.00111")))
		assert.True(t, diff.LegacyDeltaPct.Decimal.Equal(decimal.RequireFromString("0.037")))
		assert.False(t, diff.QtyKg.Valid, "no demand")
		assert.Empty(t, got[5].BacktestClass, "no backtest line")
		assert.False(t, got[5].LegacyRate.Valid)
	})

	t.Run("filters", func(t *testing.T) {
		_, n := list(t, erpintegration.StdDetailFilter{BacktestClass: "DIFF"})
		assert.Equal(t, 1, n)
		_, n = list(t, erpintegration.StdDetailFilter{BacktestClass: "ONLY_LEGACY"})
		assert.Zero(t, n)
		_, n = list(t, erpintegration.StdDetailFilter{Source: "GOAPPS_DERIVED"})
		assert.Equal(t, 3, n)
		_, n = list(t, erpintegration.StdDetailFilter{Source: "GOAPPS_AX", Status: "OK", Basis: "COST"})
		assert.Equal(t, 3, n)
		_, n = list(t, erpintegration.StdDetailFilter{Search: "yrn000002"})
		assert.Equal(t, 2, n, "item code, case-insensitive")
		_, n = list(t, erpintegration.StdDetailFilter{Search: "yarn yrn000001"})
		assert.Equal(t, 2, n, "item name")
		_, n = list(t, erpintegration.StdDetailFilter{Search: "%"})
		assert.Zero(t, n, "LIKE wildcards are literal")
		_, n = list(t, erpintegration.StdDetailFilter{ReconStatus: "MATCH"})
		assert.Zero(t, n)
		_, err := f.raw.ExecContext(ctx, `UPDATE cst_erp_std_cost SET cesc_recon_status = 'MATCH', cesc_erp_rate = 1.234567
			WHERE cesc_batch_id = $1 AND cesc_grade_code = 'AX'`, id)
		require.NoError(t, err)
		got, n := list(t, erpintegration.StdDetailFilter{ReconStatus: "MATCH"})
		assert.Equal(t, 3, n)
		assert.Equal(t, "MATCH", got[0].ReconStatus)
		assert.True(t, got[0].ErpRate.Decimal.Equal(decimal.RequireFromString("1.234567")))
	})

	t.Run("pagination", func(t *testing.T) {
		all, _ := list(t, erpintegration.StdDetailFilter{})
		p2, total := list(t, erpintegration.StdDetailFilter{Limit: 4, Offset: 4})
		assert.Equal(t, 6, total)
		require.Len(t, p2, 2)
		assert.Equal(t, all[4].Key, p2[0].Key)
		past, total := list(t, erpintegration.StdDetailFilter{Limit: 4, Offset: 40})
		assert.Equal(t, 6, total)
		assert.Empty(t, past)
	})
}
