// Gated by INTEGRATION_TEST=true; requires a reachable, migrated ppc_db (see
// openPPCDB). Verifies PRD 13 v1.2 downtime loss kinds: de_loss_type is derived
// from the reason category on write, and the daily-performance idle-position KPI
// counts only POSITION events.
package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mutugading/goapps-backend/services/ppc/internal/domain/dailyperf"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

func TestDowntimeLossType_DerivedAndCounted_Integration(t *testing.T) {
	if os.Getenv("INTEGRATION_TEST") != "true" {
		t.Skip("Skipping integration test. Set INTEGRATION_TEST=true to run.")
	}
	db := openPPCDB(t)
	ctx := context.Background()

	// machine_area is constrained to TXT/SPG/TWT, so the KPI is asserted as a
	// delta over a far-future date rather than as an absolute count.
	const area = "TXT"
	suffix := time.Now().UnixNano() % 1_000_000
	machineNo := fmt.Sprintf("ZL%06d", suffix)
	date := time.Date(2031, 3, 10, 0, 0, 0, 0, time.UTC)
	dash := postgres.NewDashboardRepository(db)
	before, err := dash.AreaAggregate(ctx, area, date, false)
	require.NoError(t, err)

	var machineID, idleReasonID, downReasonID int64
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO machine (machine_no, machine_area, machine_is_active) VALUES ($1, $2, TRUE) RETURNING machine_id`,
		machineNo, area).Scan(&machineID))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO downtime_reason_master (drm_area, drm_code, drm_name, drm_category)
		 VALUES ($1, $2, 'Idle position (test)', 'IDLE_POSITION') RETURNING drm_id`,
		area, fmt.Sprintf("IP%06d", suffix)).Scan(&idleReasonID))
	require.NoError(t, db.QueryRowContext(ctx,
		`INSERT INTO downtime_reason_master (drm_area, drm_code, drm_name, drm_category)
		 VALUES ($1, $2, 'Machine down (test)', 'MACHINE_DOWN') RETURNING drm_id`,
		area, fmt.Sprintf("MD%06d", suffix)).Scan(&downReasonID))
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = db.ExecContext(cctx, `DELETE FROM downtime_event WHERE de_machine_id = $1`, machineID)
		_, _ = db.ExecContext(cctx, `DELETE FROM machine_shift_log WHERE msl_machine_id = $1`, machineID)
		_, _ = db.ExecContext(cctx, `DELETE FROM downtime_reason_master WHERE drm_id IN ($1, $2)`, idleReasonID, downReasonID)
		_, _ = db.ExecContext(cctx, `DELETE FROM machine WHERE machine_id = $1`, machineID)
	})

	repo := postgres.NewDailyPerfRepository(db)
	log, err := dailyperf.NewMachineShiftLog(dailyperf.NewShiftLogParams{
		MachineID: machineID, Date: date, Shift: "1", PositionsTotal: 240,
		PositionsRunning: 230, RunningMinutes: 420, Status: "FINAL", InputBy: 1,
	})
	require.NoError(t, err)
	require.NoError(t, repo.Upsert(ctx, log))

	dur := int32(30)
	pos := "12"
	events := []*dailyperf.DowntimeEvent{
		{MachineID: machineID, Date: date, Shift: "1", ReasonID: idleReasonID, PositionNo: &pos, DurationMin: &dur, InputBy: 1, InputAt: time.Now()},
		{MachineID: machineID, Date: date, Shift: "1", ReasonID: idleReasonID, DurationMin: &dur, InputBy: 1, InputAt: time.Now()},
		{MachineID: machineID, Date: date, Shift: "1", ReasonID: downReasonID, DurationMin: &dur, InputBy: 1, InputAt: time.Now()},
	}
	require.NoError(t, repo.ReplaceDowntimeForShiftLog(ctx, log.ID(), events))

	rows, err := db.QueryContext(ctx,
		`SELECT de_loss_type, COUNT(*) FROM downtime_event WHERE de_machine_id = $1 GROUP BY 1`, machineID)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	got := map[string]int{}
	for rows.Next() {
		var lt string
		var n int
		require.NoError(t, rows.Scan(&lt, &n))
		got[lt] = n
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, map[string]int{"POSITION": 2, "TIME": 1}, got)

	agg, err := dash.AreaAggregate(ctx, area, date, false)
	require.NoError(t, err)
	assert.Equal(t, 2, agg.IdleToday-before.IdleToday)
	assert.Equal(t, 2, agg.IdleMTD-before.IdleMTD)
}
