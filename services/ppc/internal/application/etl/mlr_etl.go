package etl

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

// mlrEntryTable is the Oracle source table name and watermark key for the MLR ETL.
const mlrEntryTable = "PRD_TXT_MLR_ENTRY"

// MlrEntrySource lists MLR entries changed after the watermark. A nil
// implementation (Oracle unavailable) is tolerated by the usecase.
type MlrEntrySource interface {
	ListMlrEntries(ctx context.Context, watermark time.Time) ([]oracle.MlrEntryRow, error)
}

// MlrStagingRepo is the write surface the MLR ETL needs. Implemented by
// postgres.ETLRepository.
type MlrStagingRepo interface {
	GetWatermark(ctx context.Context, table string) (time.Time, error)
	AdvanceWatermark(ctx context.Context, table string, ts time.Time) error
	UpsertMlrEntries(ctx context.Context, rows []postgres.MlrStagingRow) error
}

// MlrEntryETL copies legacy MLR entries (all areas, all statuses) from
// MGTAPPS.PRD_TXT_MLR_ENTRY into mlr_entry_staging (PL004, PLD-02). It stores rows
// as-is; matching them to plan items is PL005's job.
type MlrEntryETL struct {
	source     MlrEntrySource
	repo       MlrStagingRepo
	bufferMins int
	afterRun   func(ctx context.Context)
}

// WithAfterRun attaches a hook called after every successful run in which Oracle
// was reachable (PL005: the MLR matcher). Runs with nothing pulled still call it,
// so plan-item edits and the date window are picked up on schedule.
func (e *MlrEntryETL) WithAfterRun(fn func(ctx context.Context)) *MlrEntryETL {
	e.afterRun = fn
	return e
}

// NewMlrEntryETL builds the usecase. source may be nil (Oracle unavailable);
// bufferMins rewinds the advanced watermark so late rows re-enter next run.
func NewMlrEntryETL(source MlrEntrySource, repo MlrStagingRepo, bufferMins int) *MlrEntryETL {
	if bufferMins < 0 {
		bufferMins = 0
	}
	return &MlrEntryETL{source: source, repo: repo, bufferMins: bufferMins}
}

// Run executes one incremental pass. A nil source is a no-op. The batch is
// upserted in one transaction before the watermark advances, so a failure means
// the same rows are pulled again next run (the upsert is idempotent).
func (e *MlrEntryETL) Run(ctx context.Context) (Result, error) {
	res, err := e.pull(ctx)
	if err == nil && res.OracleUp && e.afterRun != nil {
		e.afterRun(ctx)
	}
	return res, err
}

// pull is one incremental copy pass (see Run).
func (e *MlrEntryETL) pull(ctx context.Context) (Result, error) {
	res := Result{}
	if e.source == nil {
		log.Info().Msg("mlr entry ETL: oracle unavailable, skipping run")
		return res, nil
	}

	watermark, err := e.repo.GetWatermark(ctx, mlrEntryTable)
	if err != nil {
		return res, err
	}
	rows, err := e.source.ListMlrEntries(ctx, watermark)
	if err != nil {
		return res, err
	}
	res.OracleUp = true
	res.Pulled = len(rows)
	if len(rows) == 0 {
		return res, nil
	}

	staging := make([]postgres.MlrStagingRow, 0, len(rows))
	var maxSeen time.Time
	for i := range rows {
		if rows[i].SourceUpdated.After(maxSeen) {
			maxSeen = rows[i].SourceUpdated
		}
		staging = append(staging, mapMlrEntryRow(rows[i]))
	}
	if err := e.repo.UpsertMlrEntries(ctx, staging); err != nil {
		return res, err
	}
	res.Upserted = len(staging)

	advanced := maxSeen.Add(-time.Duration(e.bufferMins) * time.Minute)
	if advanced.After(watermark) {
		if err := e.repo.AdvanceWatermark(ctx, mlrEntryTable, advanced); err != nil {
			return res, err
		}
	}
	return res, nil
}

// mapMlrEntryRow maps an Oracle MLR entry to a staging row (field for field).
func mapMlrEntryRow(r oracle.MlrEntryRow) postgres.MlrStagingRow {
	return postgres.MlrStagingRow{
		SysID:         r.SysID,
		TransNo:       r.TransNo,
		Area:          r.Area,
		Date:          r.Date,
		MachineNo:     r.MachineNo,
		LotNo:         r.LotNo,
		SoNo:          r.SoNo,
		SoiSysID:      r.SoiSysID,
		ItemCode:      r.ItemCode,
		ItemDesc:      r.ItemDesc,
		ShadeCode:     r.ShadeCode,
		Grade:         r.Grade,
		Qty:           r.Qty,
		Status:        r.Status,
		SubmitMlrAt:   r.SubmitMlrAt,
		SysIDRef:      r.SysIDRef,
		SourceUpdated: r.SourceUpdated,
	}
}
