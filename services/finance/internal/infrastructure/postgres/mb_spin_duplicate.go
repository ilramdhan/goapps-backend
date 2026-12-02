// Package postgres provides PostgreSQL implementations for domain repositories.
//
// This file holds the MB Spin duplicate/lineage PRIMITIVES only (phase P8-b).
// ⛔ No recalc rule, no dozing scaling, no impact preview lives here — those are
// application-layer concerns. This layer answers three questions and nothing
// more: clone one row, list a parent's recalc candidates, is this ORION code
// taken.
//
// ⛔ ISOLATION: nothing in this file may reach into the calc-engine v2 (rmcost).
// Duplicating a spin never propagates into yarn products (D24) — the chain stops
// at the child spin.
package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// DuplicateSpin transactionally clones one spin into a fresh R&D child.
//
// Steps, in the order the design fixes them:
//  1. BEGIN
//  2. SELECT ... FOR UPDATE the source row — the lock is what makes the cycle
//     check meaningful: without it a concurrent re-parent could slip in between
//     the walk-up and the INSERT.
//  3. assertNoParentCycle via the pure domain rule, reading through this same tx
//  4. INSERT the clone
//  5. COMMIT
func (r *MBSpinRepository) DuplicateSpin(ctx context.Context, in mbspin.DuplicateInput) (mbspin.DuplicateOutput, error) {
	if in.SourceSpinID == uuid.Nil {
		return mbspin.DuplicateOutput{}, mbspin.ErrNotFound
	}
	if in.ActorUserID == "" {
		return mbspin.DuplicateOutput{}, mbspin.ErrEmptyCreatedBy
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return mbspin.DuplicateOutput{}, fmt.Errorf("begin tx: %w", err)
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			_ = rbErr
		}
	}()

	src, err := r.lockSourceSpin(ctx, tx, in.SourceSpinID, in.RequireLiveHead)
	if err != nil {
		return mbspin.DuplicateOutput{}, err
	}

	// Only a root spin (mbs_parent_spin_id IS NULL) may be duplicated: this caps
	// lineage depth at one level and rejects re-duplicating an already-cloned
	// spin. Checked here, at the same locked-row snapshot used by
	// AssertNoParentCycle below, so a concurrent re-parent cannot slip past it —
	// mirroring why the source row is loaded FOR UPDATE in the first place.
	//
	// A self-referencing parent (mbs_parent_spin_id = mbs_id) is not an ordinary
	// "already duplicated" source — migration 000484 deliberately allows the DB
	// to store that self-loop, and it must surface as ErrParentCycle so the
	// caller sees a lineage-integrity failure, not a routine re-duplication
	// rejection.
	if err := rejectClonedSource(src, in.SourceSpinID); err != nil {
		return mbspin.DuplicateOutput{}, err
	}

	depth, err := mbspin.AssertNoParentCycle(in.SourceSpinID, r.txParentLookup(ctx, tx))
	if err != nil {
		return mbspin.DuplicateOutput{}, err
	}

	name, err := mbspin.CloneMgtName(src.MgtName, in.MgtName)
	if err != nil {
		return mbspin.DuplicateOutput{}, err
	}

	fg, err := r.prepareCloneFg(ctx, tx, src, in)
	if err != nil {
		return mbspin.DuplicateOutput{}, err
	}

	newID, err := r.insertClone(ctx, tx, src, in, name, fg)
	if err != nil {
		return mbspin.DuplicateOutput{}, err
	}

	if err := tx.Commit(); err != nil {
		return mbspin.DuplicateOutput{}, fmt.Errorf("commit duplicate spin: %w", err)
	}
	committed = true

	return mbspin.DuplicateOutput{
		NewSpinID:    newID,
		ParentSpinID: in.SourceSpinID,
		HeadID:       src.HeadID,
		MgtName:      name,
		LineageDepth: depth,
	}, nil
}

// rejectClonedSource rejects a source that already has a parent (see DuplicateSpin comment):
// self-loop => ErrParentCycle, otherwise ErrAlreadyDuplicated.
func rejectClonedSource(src *mbSpinCloneSource, sourceID uuid.UUID) error {
	if !src.ParentSpinID.Valid {
		return nil
	}
	if parentID := nullableUUIDPtr(src.ParentSpinID); parentID != nil && *parentID == sourceID {
		return mbspin.ErrParentCycle
	}
	return mbspin.ErrAlreadyDuplicated
}

// cloneFg is the validated FG link written by insertClone. A zero cloneFg (productID == 0) writes NULL for
// mbs_fg_product_id / mbs_fg_item_code / mbs_fg_link_source.
type cloneFg struct {
	productID int64
	itemCode  *string
}

// prepareCloneFg enforces design §2.1 for a duplicate with in.FgProductID set, inside the
// duplicate tx: the product must be an active POY (ErrFgNotPoy), its shade must equal the
// SOURCE spin's shade (ErrFgShadeMismatch; an empty POY shade is filled with it). Returns nil
// when no FG was requested.
func (r *MBSpinRepository) prepareCloneFg(
	ctx context.Context, tx *sql.Tx, src *mbSpinCloneSource, in mbspin.DuplicateInput,
) (cloneFg, error) {
	if in.FgProductID == nil || *in.FgProductID == 0 {
		return cloneFg{}, nil
	}
	poy, err := getFgProductOn(ctx, tx, *in.FgProductID, true)
	if err != nil {
		return cloneFg{}, err
	}
	if poy.TypeCode != "POY" || !poy.IsActive {
		return cloneFg{}, mbspin.ErrFgNotPoy
	}
	poyShade := ""
	if poy.ShadeCode != nil {
		poyShade = *poy.ShadeCode
	}
	fill, err := mbspin.CheckFgShade(src.ShadeCode.String, poyShade)
	if err != nil {
		return cloneFg{}, err
	}
	if fill && strings.TrimSpace(src.ShadeCode.String) != "" {
		if _, err := fillEmptyFgShadeOn(ctx, tx, poy.ID, strings.TrimSpace(src.ShadeCode.String), in.ActorUserID); err != nil {
			return cloneFg{}, err
		}
	}
	item := poy.ErpItemCode
	if item != nil && strings.TrimSpace(*item) == "" {
		item = nil
	}
	return cloneFg{productID: poy.ID, itemCode: item}, nil
}

// ListChildren returns the direct recalc CANDIDATES of a parent spin (A6).
//
// The status filter is part of the contract, not an optimization: non-R&D
// children are excluded here (A7) so no caller can accidentally overwrite an
// actual production row. ⛔ Single level — this never recurses (R13).
func (r *MBSpinRepository) ListChildren(ctx context.Context, parentID uuid.UUID) ([]*mbspin.Entity, error) {
	rows, err := r.db.QueryContext(ctx,
		r.selectCols()+` WHERE mbs_parent_spin_id = $1 AND deleted_at IS NULL AND mbs_status = $2
		                 ORDER BY created_at ASC, mbs_id ASC`,
		parentID, mbspin.StatusRnD,
	)
	if err != nil {
		return nil, fmt.Errorf("list mb spin children: %w", err)
	}
	defer closeRows(rows)

	var items []*mbspin.Entity
	for rows.Next() {
		e, scanErr := r.scanRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate mb spin children: %w", err)
	}
	return items, nil
}

// ExistsByOrionItemCode reports whether the code is already taken by a live spin.
//
// ⚠ Callers must invoke this ONLY for a code that is changing (see the interface
// doc): running it on an unchanged code would reject every one of the 466 legacy
// rows that share a duplicated code.
func (r *MBSpinRepository) ExistsByOrionItemCode(ctx context.Context, code string) (bool, error) {
	if code == "" {
		return false, nil
	}
	var exists bool
	err := r.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM mst_mb_spin WHERE mbs_orion_item_code = $1 AND deleted_at IS NULL)`, code,
	).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("exists by orion item code: %w", err)
	}
	return exists, nil
}

// =============================================================================
// Helpers
// =============================================================================

// mbSpinCloneSource carries only the columns the clone actually needs. It is
// deliberately narrower than mbSpinDTO: reading the whole row would invite
// copying a column that A5/D19 says must be nulled.
type mbSpinCloneSource struct {
	HeadID          uuid.UUID
	MgtName         string
	Denier          sql.NullFloat64
	Filament        sql.NullInt64
	Dozing          sql.NullFloat64
	CC              sql.NullString
	CostRateMkt     sql.NullFloat64
	MBSLdrPrsn      sql.NullFloat64
	MBSRunLdrPct    sql.NullFloat64
	MBSFinalProduct sql.NullString
	Lesture         sql.NullString
	CostProductID   sql.NullInt64
	// Shade/cross-section/VS/lusture copy-down (D31/D32 gate, added P1-T1).
	ShadeCode    sql.NullString
	ShadeName    sql.NullString
	CrossSection sql.NullString
	VSNumber     sql.NullString
	LustureCode  sql.NullString
	// LDR provenance (D32=A). LDRType and LDRIsActual are NOT NULL in storage
	// (see mbSpinDTO), so they read directly without a sql.Null wrapper.
	LDRCalculatedPct sql.NullFloat64
	LDRAdjustmentPct sql.NullFloat64
	LDRType          string
	LDRIsActual      bool
	// MBCosting is read from the source so it can be copied onto the clone
	// (D31=B) — previously absent from this struct because insertClone nulled
	// mbs_mb_costing directly instead of copying it.
	MBCosting sql.NullString
	// ParentSpinID is the source's OWN mbs_parent_spin_id (not the clone's,
	// which is always set to the source's id). A non-NULL value here means the
	// source is itself a previously duplicated child, which DuplicateSpin must
	// reject (ErrAlreadyDuplicated) before any further lineage/insert work.
	ParentSpinID sql.NullString
	// HeadLive is false when the parent MB head is soft-deleted or inactive.
	HeadLive bool
}

// lockSourceSpin loads the clonable columns of the source under FOR UPDATE.
//
// mbs_cost_product_id is taken from the parent HEAD, not from the source spin:
// the head is the owner of record (the spin column is a derived copy, D18), so
// reading the head keeps a clone correct even for a source row that predates the
// 000490 backfill. NULL is a legitimate result for a DRAFT head (D23).
//
// FOR UPDATE OF s pins only mst_mb_spin — the joined head must not be locked by
// a duplicate.
func (r *MBSpinRepository) lockSourceSpin(ctx context.Context, tx *sql.Tx, id uuid.UUID, requireLiveHead bool) (*mbSpinCloneSource, error) {
	var s mbSpinCloneSource
	err := tx.QueryRowContext(ctx, `
		SELECT s.mbs_mbh_id, s.mbs_mgt_name,
		       s.mbs_denier, s.mbs_filament, s.mbs_dozing,
		       s.mbs_cc, s.mbs_cost_rate_mkt,
		       s.mbs_ldr_prsn, s.mbs_run_ldr_pct, s.mbs_final_product,
		       s.mbs_lesture, h.mbh_cost_product_id,
		       s.mbs_shade_code, s.mbs_shade_name, s.mbs_cross_section,
		       s.mbs_vs_number, s.mbs_lusture_code,
		       s.mbs_ldr_calculated_pct, s.mbs_ldr_adjustment_pct,
		       s.mbs_ldr_type, s.mbs_ldr_is_actual,
		       s.mbs_mb_costing, s.mbs_parent_spin_id,
		       (h.deleted_at IS NULL AND h.mbh_is_active)
		  FROM mst_mb_spin s
		  JOIN mst_mb_head h ON h.mbh_id = s.mbs_mbh_id
		 WHERE s.mbs_id = $1 AND s.deleted_at IS NULL
		   FOR UPDATE OF s`, id,
	).Scan(
		&s.HeadID, &s.MgtName,
		&s.Denier, &s.Filament, &s.Dozing,
		&s.CC, &s.CostRateMkt,
		&s.MBSLdrPrsn, &s.MBSRunLdrPct, &s.MBSFinalProduct,
		&s.Lesture, &s.CostProductID,
		&s.ShadeCode, &s.ShadeName, &s.CrossSection,
		&s.VSNumber, &s.LustureCode,
		&s.LDRCalculatedPct, &s.LDRAdjustmentPct,
		&s.LDRType, &s.LDRIsActual,
		&s.MBCosting, &s.ParentSpinID, &s.HeadLive,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, mbspin.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock source mb spin: %w", err)
	}
	if requireLiveHead && !s.HeadLive {
		return nil, mbspin.ErrDuplicateSourceNotLive
	}
	return &s, nil
}

// txParentLookup adapts a single mbs_parent_spin_id read to the domain's
// ParentLookup, bound to this transaction so the walk-up sees the same snapshot
// the FOR UPDATE established.
//
// A row that has vanished reports "no parent" rather than an error: fk_mbs_parent_spin
// is ON DELETE SET NULL and an ancestor may be soft-deleted, so a dangling
// pointer terminates the chain instead of failing the duplicate.
func (r *MBSpinRepository) txParentLookup(ctx context.Context, tx *sql.Tx) mbspin.ParentLookup {
	return func(id uuid.UUID) (*uuid.UUID, error) {
		var parent sql.NullString
		err := tx.QueryRowContext(ctx,
			`SELECT mbs_parent_spin_id FROM mst_mb_spin WHERE mbs_id = $1`, id,
		).Scan(&parent)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read parent spin id: %w", err)
		}
		return nullableUUIDPtr(parent), nil
	}
}

// insertClone writes the clone row. The column policy of A5/D19 (as amended by
// D31/D32) is expressed literally in the SQL so it can be read off the
// statement:
//
//	mbs_oracle_sys_id / mbs_orion_item_code                  => NULL (D19, unchanged)
//	mbs_status                                                => 'R and D' (D5)
//	mbs_ldr_is_fixed / mbs_dozing_is_fixed                    => FALSE, explicit (ldr_is_fixed TRUE when an explicit LDR is given)
//	mbs_mb_costing                                            => COPIED from source (D31=B)
//	mbs_shade_code / mbs_shade_name                           => COPIED from source
//	mbs_cross_section                                         => DuplicateInput.CrossSection, else COPIED
//	mbs_vs_number / mbs_lusture_code                          => COPIED from source
//	LDR, explicit DuplicateInput.RunLDRPct                    => run_ldr = calculated = value,
//	                                                              adjustment NULL, ACTUAL, actual+fixed TRUE
//	LDR, RunLDRPct nil (mb-doz-cross)                         => run_ldr NULL, calculated =
//	                                                              DuplicateInput.LDRCalculatedPct (the
//	                                                              application-scaled value) else source,
//	                                                              adjustment NULL, CALCULATED
//	                                                              (NOT_CALCULATED when calculated is NULL),
//	                                                              actual/fixed FALSE
//	mbs_fg_product_id / mbs_fg_item_code / mbs_fg_link_source => the chosen FG + item-code
//	                                                              snapshot + 'DUPLICATE' when
//	                                                              DuplicateInput.FgProductID is
//	                                                              set, else NULL x3 (source FG
//	                                                              is never copied)
//
// ⚠ The two FALSE literals for mbs_ldr_is_fixed / mbs_dozing_is_fixed are
// MANDATORY and must never become NULL: NULL is interpreted as "fixed"
// (mbspin.IsFixedLDR / IsFixedDozing), so a NULL clone would be silently and
// permanently excluded from every future recalc.
func (r *MBSpinRepository) insertClone(
	ctx context.Context, tx *sql.Tx, src *mbSpinCloneSource, in mbspin.DuplicateInput, name string, fg cloneFg,
) (uuid.UUID, error) {
	denier := src.Denier
	if in.Denier != nil {
		denier = sql.NullFloat64{Float64: *in.Denier, Valid: true}
	}
	filament := src.Filament
	if in.Filament != nil {
		filament = sql.NullInt64{Int64: int64(*in.Filament), Valid: true}
	}

	crossSection := src.CrossSection
	if in.CrossSection != nil {
		crossSection = sql.NullString{String: *in.CrossSection, Valid: true}
	}

	// Default (no explicit LDR): the clone gets only a CALCULATED LDR — the
	// source's scaled to the clone's denier/filament by the application layer
	// (or copied verbatim when it could not be scaled). The parent's run_ldr and
	// adjustment are never inherited: they belong to the parent's own plan.
	ldrCalc := src.LDRCalculatedPct
	if in.LDRCalculatedPct != nil {
		ldrCalc = sql.NullFloat64{Float64: math.Round(*in.LDRCalculatedPct*1e4) / 1e4, Valid: true}
	}
	runLDR, ldrAdj, ldrActual := sql.NullFloat64{}, sql.NullFloat64{}, false
	ldrType := mbspin.LDRTypeNotCalculated
	if ldrCalc.Valid {
		ldrType = mbspin.LDRTypeCalculated
	}
	// Explicit LDR for the clone: run_ldr = calculated = value, adjustment NULL,
	// locked ACTUAL + fixed (SetActualLDR semantics) so the parent's cascade skips it.
	if in.RunLDRPct != nil {
		// Round to 4dp (the column scale) so the stored value is deterministic.
		v := sql.NullFloat64{Float64: math.Round(*in.RunLDRPct*1e4) / 1e4, Valid: true}
		runLDR, ldrCalc, ldrAdj, ldrActual = v, v, sql.NullFloat64{}, true
		ldrType = mbspin.LDRTypeActual
	}

	// FG link: only when the caller chose one (validated by prepareCloneFg). The source's own
	// FG is NEVER copied — it would immediately violate uix_mbs_shade_fg_live (same shade+FG).
	var fgID sql.NullInt64
	var fgItem, fgSource sql.NullString
	if fg.productID != 0 {
		fgID = sql.NullInt64{Int64: fg.productID, Valid: true}
		if fg.itemCode != nil {
			fgItem = sql.NullString{String: *fg.itemCode, Valid: true}
		}
		fgSource = sql.NullString{String: mbspin.FgLinkSourceDuplicate, Valid: true}
	}

	newID := uuid.New()
	now := time.Now()
	_, err := tx.ExecContext(ctx, `
		INSERT INTO mst_mb_spin (
			mbs_id, mbs_mbh_id, mbs_mgt_name,
			mbs_oracle_sys_id, mbs_orion_item_code, mbs_mb_costing,
			mbs_denier, mbs_filament, mbs_dozing,
			mbs_cc, mbs_cost_rate_mkt,
			mbs_status, mbs_ldr_prsn, mbs_run_ldr_pct, mbs_final_product, mbs_lesture,
			mbs_ldr_is_fixed, mbs_dozing_is_fixed,
			mbs_shade_code, mbs_shade_name, mbs_cross_section,
			mbs_vs_number, mbs_lusture_code,
			mbs_ldr_calculated_pct, mbs_ldr_adjustment_pct, mbs_ldr_type, mbs_ldr_is_actual,
			mbs_parent_spin_id, mbs_duplicated_at, mbs_duplicated_by,
			mbs_cost_product_id,
			mbs_fg_product_id, mbs_fg_item_code, mbs_fg_link_source,
			mbs_is_active, created_at, created_by
		) VALUES (
			$1, $2, $3,
			NULL, NULL, $4,
			$5, $6, $7,
			$8, $9,
			$10, $11, $12, $13, $14,
			$32, FALSE,
			$15, $16, $17,
			$18, $19,
			$20, $21, $22, $31,
			$23, $24, $25,
			$26,
			$27, $28, $29,
			TRUE, $30, $25
		)`,
		newID, src.HeadID, name,
		src.MBCosting,
		denier, filament, src.Dozing,
		src.CC, src.CostRateMkt,
		mbspin.StatusRnD, src.MBSLdrPrsn, runLDR, src.MBSFinalProduct, src.Lesture,
		src.ShadeCode, src.ShadeName, crossSection,
		src.VSNumber, src.LustureCode,
		ldrCalc, ldrAdj, ldrType,
		in.SourceSpinID, now, in.ActorUserID,
		src.CostProductID,
		fgID, fgItem, fgSource,
		now, ldrActual, ldrActual,
	)
	if err != nil {
		if mapped := mapMBSpinUniqueErr(err); mapped != nil {
			return uuid.Nil, mapped
		}
		return uuid.Nil, fmt.Errorf("insert cloned mb spin: %w", err)
	}
	return newID, nil
}
