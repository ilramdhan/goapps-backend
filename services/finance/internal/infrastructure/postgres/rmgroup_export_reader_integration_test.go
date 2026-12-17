package postgres_test

import (
	"context"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	appgroup "github.com/mutugading/goapps-backend/services/finance/internal/application/rmgroup"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
	"github.com/mutugading/goapps-backend/services/finance/internal/testutil/pgcontainer"
)

// Runs on a throwaway testcontainers PostgreSQL; gated by INTEGRATION_TEST=true.
func TestRMGroupExportReader(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	ctx := context.Background()
	srv := pgcontainer.Start(ctx, t)
	raw := srv.CreateDatabase(t, "rmgroup_export", "")
	m, err := pgcontainer.NewMigrator(ctx, raw, "../../../migrations/postgres")
	require.NoError(t, err)
	require.NoError(t, m.Up(ctx))
	exec := func(q string, a ...any) {
		t.Helper()
		_, err := raw.ExecContext(ctx, q, a...)
		require.NoError(t, err)
	}

	hA, hB := uuid.New(), uuid.New()
	for _, h := range []struct {
		id         uuid.UUID
		code, name string
	}{{hA, "ITG-A", "Alpha"}, {hB, "ITG-B", "Beta empty"}} {
		exec(`INSERT INTO cst_rm_group_head (group_head_id, group_code, group_name, created_by) VALUES ($1,$2,$3,'itest')`, h.id, h.code, h.name)
	}
	dA, dGone := uuid.New(), uuid.New()
	exec(`INSERT INTO cst_rm_group_detail (group_detail_id, group_head_id, item_code, grade_code, sort_order, created_by) VALUES ($1,$2,'ITEM1','G1',1,'itest')`, dA, hA)
	exec(`INSERT INTO cst_rm_group_detail (group_detail_id, group_head_id, item_code, grade_code, sort_order, created_by, deleted_at) VALUES ($1,$2,'ITEM2','G1',2,'itest',NOW())`, dGone, hA)
	var costID uuid.UUID
	require.NoError(t, raw.QueryRowContext(ctx, `INSERT INTO cst_rm_cost (period, rm_code, rm_type, group_head_id, cost_val, flag_valuation, flag_marketing, flag_simulation, flag_valuation_used, flag_marketing_used, flag_simulation_used, created_by)
		VALUES ('202612','ITG-A','GROUP',$1,7.5,'CONS','CONS','CONS','CONS','CONS','CONS','itest') RETURNING rm_cost_id`, hA).Scan(&costID))
	exec(`INSERT INTO cst_rm_cost_detail (rm_cost_id, period, group_head_id, group_detail_id, item_code, grade_code, cons_rate) VALUES ($1,'202612',$2,$3,'ITEM1','G1',2.5)`, costID, hA, dA)
	exec(`INSERT INTO cst_item_cons_stk_po (period, item_code, grade_code, last_po_dt1) VALUES ('202612','ITEM1','G1','2026-05-28')`)

	repo := postgres.NewRMGroupRepository(postgres.NewDBFromSQL(raw))
	latest, err := repo.LatestExportPeriod(ctx)
	require.NoError(t, err)
	require.Equal(t, "202612", latest)

	rows, err := repo.ListExportRows(ctx, appgroup.ExportFilter{Period: "202612", Search: "itg-"})
	require.NoError(t, err)
	require.Len(t, rows, 2) // A with 1 active item, B with none
	require.Equal(t, "ITEM1", rows[0].ItemCode)
	require.InDelta(t, 7.5, *rows[0].CostVal, 1e-9)
	require.InDelta(t, 2.5, *rows[0].ItemConsRate, 1e-9)
	require.NotNil(t, rows[0].LastPODate1)
	require.Equal(t, "ITG-B", rows[1].GroupCode)
	require.Empty(t, rows[1].ItemCode)

	rows, err = repo.ListExportRows(ctx, appgroup.ExportFilter{Period: "202612", GroupHeadIDs: []uuid.UUID{hB}})
	require.NoError(t, err)
	require.Len(t, rows, 1)

	// Period without cost rows (or none calculated): rows still returned, values nil.
	rows, err = repo.ListExportRows(ctx, appgroup.ExportFilter{Period: "209901", Search: "itg-"})
	require.NoError(t, err)
	require.Len(t, rows, 2)
	require.Equal(t, "ITEM1", rows[0].ItemCode)
	require.Nil(t, rows[0].CostVal)
	require.Nil(t, rows[0].ItemConsRate)
}
