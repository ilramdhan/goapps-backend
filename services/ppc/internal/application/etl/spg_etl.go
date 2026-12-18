package etl

import (
	"context"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/mutugading/goapps-backend/services/ppc/internal/domain/shared"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/oracle"
	"github.com/mutugading/goapps-backend/services/ppc/internal/infrastructure/postgres"
)

// spgProductionTable is the Oracle source table name and watermark key.
const spgProductionTable = "PPC_SPG_PRODUCTION"

// SpgProductionSource lists incremental SPG production rows from Oracle. A nil
// implementation (Oracle unavailable) is tolerated by the usecase.
type SpgProductionSource interface {
	ListSpgProduction(ctx context.Context, watermark time.Time) ([]oracle.SpgProductionRow, error)
}

// SpgProductionRepo is the write/read surface the SPG ETL needs. Implemented by
// postgres.ETLRepository.
type SpgProductionRepo interface {
	GetWatermark(ctx context.Context, table string) (time.Time, error)
	AdvanceWatermark(ctx context.Context, table string, ts time.Time) error
	MatchWO(ctx context.Context, lotNo, machineNo string) (woID int64, area string, ok bool, err error)
	LotStdWeights(ctx context.Context, lotNo string) (full, unfull float64, ok bool, err error)
	UpsertSpgProductionActual(ctx context.Context, in postgres.SpgProductionActualUpsert) error
	SpgPositionMlrLines(ctx context.Context) (map[int]string, error)
	UpsertMlrSpgActual(ctx context.Context, in postgres.MlrSpgActualUpsert) error
}

// SpgProductionETL is the incremental SPG production ETL usecase. It pulls rows
// newer than the watermark, aggregates per (lot, line, date, shift), matches
// each to a WO, computes the dual doffed/transferred quantities, and upserts the
// SPG two-axis production-actual row. Aggregates without a PPC WO go to
// mlr_spg_actual per MLR sub-line instead (PL010, PLD-05).
type SpgProductionETL struct {
	source     SpgProductionSource
	repo       SpgProductionRepo
	bufferMins int
}

// NewSpgProductionETL builds the usecase. source may be nil (Oracle
// unavailable); bufferMins rewinds the advanced watermark so late TQM rows
// re-enter next run.
func NewSpgProductionETL(source SpgProductionSource, repo SpgProductionRepo, bufferMins int) *SpgProductionETL {
	if bufferMins < 0 {
		bufferMins = 0
	}
	return &SpgProductionETL{source: source, repo: repo, bufferMins: bufferMins}
}

// spgAggKey identifies one SPG production-actual row. SPG shift is not carried
// on the source row (doffing is per date), so all doffs of a lot+line+date roll
// up to a single row; shift defaults to "1".
type spgAggKey struct {
	lotNo   string
	machine string
	date    time.Time
}

// spgAggValue accumulates SPG bobbin counts and weighted doffed/transferred kg.
// Weight is applied per source row (per-doff DOFF_WT) so a shift's average is
// naturally reflected. weightedBobs tracks the bobbin base for a shift-average
// weight-per-bob on the persisted row.
type spgAggValue struct {
	grossBobbins     int
	transferredBobs  int
	cutBobbins       int
	notTransfer      int
	normalBobs       int
	downgradeBobs    int
	notCheckedBobs   int
	qtyDoffedKg      float64
	qtyTransferredKg float64
	// normalDoffBobs / qtyNormalKg: transferred bobbins and kg of DOFF_CATEGORY =
	// NORMAL doffs only (PLD-06); the all-category totals above stay untouched.
	normalDoffBobs int
	qtyNormalKg    float64
	weightBobs     int
	weightSum      float64
}

// spgGroup is one WO-path aggregate (lot + parent line + date) together with its
// split per MLR sub-line, derived from the doffing position (PLD-05 item 3). The
// split is only persisted when the lot has no PPC WO; key "" = unmapped positions.
type spgGroup struct {
	total spgAggValue
	byMlr map[string]*spgAggValue
}

// spgDoffCategoryNormal is the only DOFF_CATEGORY whose transferred kg moves plan
// progress (PLD-06); WASTE_RM, STARTUP_BREAK and CHANGEOVER are kept for reporting.
const spgDoffCategoryNormal = "NORMAL"

// spgShiftDefault is the shift assigned to SPG rows; the SPG summary is per doff
// per date, not per shift.
const spgShiftDefault = "1"

// Run executes one incremental SPG ETL pass. A nil source (Oracle unavailable)
// is a no-op (not an error). Aggregates without a WO are recorded for the MLR.
func (e *SpgProductionETL) Run(ctx context.Context) (Result, error) {
	res := Result{}
	if e.source == nil {
		log.Info().Msg("spg production ETL: oracle unavailable, skipping run")
		return res, nil
	}

	watermark, err := e.repo.GetWatermark(ctx, spgProductionTable)
	if err != nil {
		return res, err
	}

	rows, err := e.source.ListSpgProduction(ctx, watermark)
	if err != nil {
		return res, err
	}
	res.OracleUp = true
	res.Pulled = len(rows)
	if len(rows) == 0 {
		return res, nil
	}

	positions, err := e.repo.SpgPositionMlrLines(ctx)
	if err != nil {
		return res, err
	}
	aggregated, maxSeen := aggregateSpgRows(rows, positions)
	for key, grp := range aggregated {
		if err := e.processSpgAggregate(ctx, key, grp, &res); err != nil {
			return res, err
		}
	}

	advanced := maxSeen.Add(-time.Duration(e.bufferMins) * time.Minute)
	if err := e.repo.AdvanceWatermark(ctx, spgProductionTable, advanced); err != nil {
		return res, err
	}
	return res, nil
}

// aggregateSpgRows sums SPG bobbin counts and dual kg per key (and per MLR
// sub-line of the row's position) and returns the max LAST_UPDATED seen. Each
// source doff contributes its own weight-per-bob so dual quantities remain
// accurate across mixed-weight doffs.
func aggregateSpgRows(rows []oracle.SpgProductionRow, positions map[int]string) (map[spgAggKey]*spgGroup, time.Time) {
	aggregated := make(map[spgAggKey]*spgGroup)
	var maxSeen time.Time
	for i := range rows {
		row := rows[i]
		if row.LastUpdated.After(maxSeen) {
			maxSeen = row.LastUpdated
		}
		key := spgAggKey{lotNo: row.LotNo, machine: row.MachineLine, date: row.DoffDate}
		grp, ok := aggregated[key]
		if !ok {
			grp = &spgGroup{byMlr: make(map[string]*spgAggValue)}
			aggregated[key] = grp
		}
		accumulateSpgRow(&grp.total, row)
		code := positions[row.PositionNo]
		part, ok := grp.byMlr[code]
		if !ok {
			part = &spgAggValue{}
			grp.byMlr[code] = part
		}
		accumulateSpgRow(part, row)
	}
	return aggregated, maxSeen
}

// accumulateSpgRow folds one Oracle doff row into the running aggregate. The
// doffed basis uses GROSS_BOBBINS × weight (efficiency); the transferred basis
// uses TRANSFERRED_BOBS × weight (fulfillment). DOFF_OPTION selects the standard
// fallback weight (1=Full) only when a measured DOFF_WT is absent.
func accumulateSpgRow(val *spgAggValue, row oracle.SpgProductionRow) {
	val.grossBobbins += row.GrossBobbins
	val.transferredBobs += row.TransferredBob
	val.cutBobbins += row.CutBobbins
	val.notTransfer += row.NotTransfer
	val.normalBobs += row.NormalBobs
	val.downgradeBobs += row.DowngradeBobs
	val.notCheckedBobs += row.NotCheckedBobs
	// Per-doff weighted quantities; std weights are 0 here (fallback handled at
	// persist time via measured DOFF_WT which the summary always carries).
	val.qtyDoffedKg += shared.QtySPG(row.GrossBobbins, row.DoffOption, row.WeightPerBob, 0, 0)
	val.qtyTransferredKg += shared.QtySPG(row.TransferredBob, row.DoffOption, row.WeightPerBob, 0, 0)
	if row.DoffCategory == spgDoffCategoryNormal {
		val.normalDoffBobs += row.TransferredBob
		val.qtyNormalKg += shared.QtySPG(row.TransferredBob, row.DoffOption, row.WeightPerBob, 0, 0)
	}
	if row.WeightPerBob > 0 {
		val.weightBobs += row.GrossBobbins
		val.weightSum += row.WeightPerBob * float64(row.GrossBobbins)
	}
}

// processSpgAggregate matches one aggregate to a WO and upserts its SPG
// production-actual row. When no measured weight was present, standard lot
// weights back-fill the dual quantities. A failed sanity check
// (GROSS != TRANSFERRED + CUT + NOT_TRANSFER) is logged but not fatal.
func (e *SpgProductionETL) processSpgAggregate(ctx context.Context, key spgAggKey, grp *spgGroup, res *Result) error {
	woID, area, ok, err := e.repo.MatchWO(ctx, key.lotNo, key.machine)
	if err != nil {
		return err
	}
	if !ok {
		res.Unmatched++
		return e.recordMlrSpgActuals(ctx, key, grp, res)
	}

	val := &grp.total
	e.backfillWeights(ctx, key.lotNo, val)
	logSpgSanity(key, val)

	if area == "" {
		area = "SPG"
	}
	weightPerBob := 0.0
	if val.weightBobs > 0 {
		weightPerBob = val.weightSum / float64(val.weightBobs)
	}
	upsert := postgres.SpgProductionActualUpsert{
		WOID:             woID,
		Date:             key.date,
		Shift:            spgShiftDefault,
		Area:             area,
		GrossBobbins:     val.grossBobbins,
		TransferredBobs:  val.transferredBobs,
		CutBobbins:       val.cutBobbins,
		NotTransfer:      val.notTransfer,
		NormalBobsSpg:    val.normalBobs,
		DowngradeBobsSpg: val.downgradeBobs,
		NotCheckedBobs:   val.notCheckedBobs,
		WeightPerBob:     weightPerBob,
		QtyDoffedKg:      val.qtyDoffedKg,
		QtyTransferredKg: val.qtyTransferredKg,
	}
	if err := e.repo.UpsertSpgProductionActual(ctx, upsert); err != nil {
		return err
	}
	res.Upserted++
	return nil
}

// recordMlrSpgActuals stores a no-WO SPG aggregate per MLR sub-line (PLD-05):
// lot + parent line + sub-line + doff date. Which plan item it feeds (or why
// none, incl. NO_POSITION_MAP) is decided by v_mlr_actual_allocation, not here.
func (e *SpgProductionETL) recordMlrSpgActuals(ctx context.Context, key spgAggKey, grp *spgGroup, res *Result) error {
	for code, val := range grp.byMlr {
		known := e.backfillWeights(ctx, key.lotNo, val)
		logSpgSanity(key, val)
		if code == "" {
			log.Warn().Str("lot_no", key.lotNo).Str("machine_line", key.machine).
				Msg("spg production ETL: position without MLR line map, recorded as NO_POSITION_MAP")
		}
		in := postgres.MlrSpgActualUpsert{
			LotNo:           key.lotNo,
			MachineLine:     key.machine,
			MlrMachineNo:    code,
			Date:            key.date,
			GrossBobbins:    val.grossBobbins,
			TransferredBobs: val.transferredBobs,
			CutBobbins:      val.cutBobbins,
			NotTransfer:     val.notTransfer,
			NormalBobs:      val.normalBobs,
			DowngradeBobs:   val.downgradeBobs,
			NotCheckedBobs:  val.notCheckedBobs,
		}
		if known {
			doffed, transferred, normal := val.qtyDoffedKg, val.qtyTransferredKg, val.qtyNormalKg
			in.QtyDoffedKg, in.QtyTransferredKg, in.QtyNormalKg = &doffed, &transferred, &normal
		} else {
			log.Warn().Str("lot_no", key.lotNo).Msg("spg production ETL: no measured weight and lot not in lot_master, MLR actual kept without kg")
		}
		if err := e.repo.UpsertMlrSpgActual(ctx, in); err != nil {
			return err
		}
		res.MlrRecorded++
	}
	return nil
}

// backfillWeights fills dual quantities from lot standard weights when the
// Oracle summary carried no measured per-bobbin weight (both dual sums are 0
// despite non-zero bobbins). Full doffs use the standard full weight. It reports
// whether the kg are known (measured, back-filled, or nothing doffed).
func (e *SpgProductionETL) backfillWeights(ctx context.Context, lotNo string, val *spgAggValue) bool {
	if val.qtyDoffedKg > 0 || val.grossBobbins == 0 {
		return true
	}
	stdFull, stdUnfull, hasLot, err := e.repo.LotStdWeights(ctx, lotNo)
	if err != nil {
		log.Warn().Err(err).Str("lot_no", lotNo).Msg("spg production ETL: lot std weights lookup failed")
		return false
	}
	if !hasLot {
		return false
	}
	// Bobbin fill state is unknown at aggregate level; treat as full (the
	// dominant case) for the standard-weight fallback.
	val.qtyDoffedKg = shared.QtySPG(val.grossBobbins, shared.SpgDoffOptionFull, 0, stdFull, stdUnfull)
	val.qtyTransferredKg = shared.QtySPG(val.transferredBobs, shared.SpgDoffOptionFull, 0, stdFull, stdUnfull)
	val.qtyNormalKg = shared.QtySPG(val.normalDoffBobs, shared.SpgDoffOptionFull, 0, stdFull, stdUnfull)
	return true
}

// logSpgSanity warns when the SPG bobbin identity GROSS = TRANSFERRED + CUT +
// NOT_TRANSFER does not hold; the row is still persisted (data-quality signal).
func logSpgSanity(key spgAggKey, val *spgAggValue) {
	if val.grossBobbins != val.transferredBobs+val.cutBobbins+val.notTransfer {
		log.Warn().
			Str("lot_no", key.lotNo).
			Str("machine_line", key.machine).
			Int("gross", val.grossBobbins).
			Int("transferred", val.transferredBobs).
			Int("cut", val.cutBobbins).
			Int("not_transfer", val.notTransfer).
			Msg("spg production ETL: sanity check failed (GROSS != TRANSFERRED + CUT + NOT_TRANSFER)")
	}
}
