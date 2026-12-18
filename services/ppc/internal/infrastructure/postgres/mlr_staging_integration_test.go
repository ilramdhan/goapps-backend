// Gated by INTEGRATION_TEST=true; requires a reachable, migrated ppc_db (see
// openPPCDB). Verifies PL004: MLR staging upsert is idempotent, status moves
// overwrite, and the PL005-owned match columns survive a re-sync.
package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

func TestMlrStagingUpsert_Idempotent_Integration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	db := openPPCDB(t)
	ctx := context.Background()
	sysID := fmt.Sprintf("ITEST%d", time.Now().UnixNano()%1_000_000_000)
	t.Cleanup(func() {
		_, _ = db.ExecContext(context.Background(), `DELETE FROM mlr_entry_staging WHERE mes_sys_id = $1`, sysID)
	})

	repo := postgres.NewETLRepository(db)
	qty := 2800.5
	updated := time.Date(2031, 1, 5, 8, 0, 0, 0, time.UTC)
	row := postgres.MlrStagingRow{
		SysID: sysID, TransNo: "MLR-TEST", Area: "TXT", Date: updated, MachineNo: "22A",
		LotNo: "LOTTEST", SoNo: "LSC-TEST", ItemCode: "PTY0000090", Qty: &qty, Status: "5",
		SourceUpdated: updated,
	}
	require.NoError(t, repo.UpsertMlrEntries(ctx, []postgres.MlrStagingRow{row}))
	require.NoError(t, repo.UpsertMlrEntries(ctx, []postgres.MlrStagingRow{row}))

	var n int
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM mlr_entry_staging WHERE mes_sys_id = $1`, sysID).Scan(&n))
	assert.Equal(t, 1, n, "re-upsert must not duplicate")

	// PL005 marks the row; a later status move from Oracle must keep that mark.
	_, err := db.ExecContext(ctx,
		`UPDATE mlr_entry_staging SET mes_match_status = 'UNMATCHED' WHERE mes_sys_id = $1`, sysID)
	require.NoError(t, err)

	row.Status = "6"
	row.Grade = ""
	row.SourceUpdated = updated.Add(time.Hour)
	require.NoError(t, repo.UpsertMlrEntries(ctx, []postgres.MlrStagingRow{row}))

	var status, match string
	var gotQty string
	var grade *string
	require.NoError(t, db.QueryRowContext(ctx,
		`SELECT mes_status, mes_match_status, mes_qty::TEXT, mes_grade FROM mlr_entry_staging WHERE mes_sys_id = $1`,
		sysID).Scan(&status, &match, &gotQty, &grade))
	assert.Equal(t, "6", status)
	assert.Equal(t, "UNMATCHED", match, "ETL must not overwrite PL005 match columns")
	assert.Equal(t, "2800.500", gotQty)
	assert.Nil(t, grade, "empty optional text is stored as NULL")
}
