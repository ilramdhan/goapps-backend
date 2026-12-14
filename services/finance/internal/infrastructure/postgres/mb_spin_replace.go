package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbactivesync"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbhead"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// MBSpinReplaceRepository implements mbspin.Replacer by reusing the active-sync
// existing-pair supersede helpers (no new SQL logic for the repoint itself).
type MBSpinReplaceRepository struct{ db *DB }

// NewMBSpinReplaceRepository creates an MBSpinReplaceRepository.
func NewMBSpinReplaceRepository(db *DB) *MBSpinReplaceRepository {
	return &MBSpinReplaceRepository{db: db}
}

var _ mbspin.Replacer = (*MBSpinReplaceRepository)(nil)

// replaceCheck validates the pair against the (optionally locked) rows and returns the
// old candidate and the new spin image.
func replaceCheck(ctx context.Context, tx *sql.Tx, oldID, newID uuid.UUID, lock bool) (supersedeSpin, *mbasImage, error) {
	var res mbactivesync.ItemResult
	newImg, ok, err := mbasReadReadyNewSpin(ctx, tx, newID, lock, &res)
	if err != nil {
		return supersedeSpin{}, nil, err
	}
	if !ok {
		return supersedeSpin{}, nil, replaceNewNotReadyErr(ctx, tx, newID, res.Message)
	}
	query := supersedeCandidatesBySpinQuery
	if lock {
		query += " FOR UPDATE OF s"
	}
	cands, err := queryCandidates(ctx, tx, "find replace candidate", query, oldID)
	if err != nil {
		return supersedeSpin{}, nil, err
	}
	if len(cands) == 0 {
		return supersedeSpin{}, nil, replaceOldNotLiveErr(ctx, tx, oldID)
	}
	old := cands[0]
	if old.HeadID == newImg.Spin.headID {
		return supersedeSpin{}, nil, mbspin.ErrReplaceSameHead
	}
	if _, reason, _ := mbasSupersedeBlocked(mbactivesync.SupersedeInput{}, old, newImg); reason == mbactivesync.ReasonShadeMismatch {
		return supersedeSpin{}, nil, mbspin.ErrReplaceShadeMismatch
	}
	return old, newImg, nil
}

// ReplaceSpin supersedes oldID by newID in one transaction.
func (r *MBSpinReplaceRepository) ReplaceSpin(ctx context.Context, oldID, newID uuid.UUID, actor string) (out *mbhead.SupersedeOutcome, err error) {
	if oldID == newID {
		return nil, mbspin.ErrReplaceSameSpin
	}
	err = r.db.Transaction(ctx, func(tx *sql.Tx) error {
		old, newImg, cerr := replaceCheck(ctx, tx, oldID, newID, true)
		if cerr != nil {
			return cerr
		}
		var rerr error
		out, rerr = mbasRunSupersedeSteps(ctx, tx, []supersedeSpin{old}, newImg.Spin.headID, newID, supersedeSourceReplace, actor)
		return rerr
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// PreviewReplaceSpin is the read-only dry run (read-only tx, no row locks).
func (r *MBSpinReplaceRepository) PreviewReplaceSpin(ctx context.Context, oldID, newID uuid.UUID) (*mbspin.ReplacePreview, error) {
	if oldID == newID {
		return nil, mbspin.ErrReplaceSameSpin
	}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }() //nolint:errcheck // read-only tx
	old, newImg, err := replaceCheck(ctx, tx, oldID, newID, false)
	if err != nil {
		return nil, err
	}
	news, err := queryCandidates(ctx, tx, "read new spin", supersedeCandidatesBySpinQuery, newID)
	if err != nil {
		return nil, err
	}
	p := &mbspin.ReplacePreview{OldSpin: replaceInfo(old)}
	if len(news) > 0 {
		p.NewSpin = replaceInfo(news[0])
	} else {
		p.NewSpin = mbspin.ReplaceSpinInfo{SpinID: newID, ShadeCode: newImg.Spin.ShadeCode, HeadID: newImg.Spin.headID}
	}
	exclude := []string{oldID.String()}
	if p.WillDeactivateHead, err = supersedeHeadWillDeactivateOn(ctx, tx, old.HeadID, exclude); err != nil {
		return nil, err
	}
	if p.WillDeactivateProduct, err = supersedeProductWillDeactivateOn(ctx, tx, old.MBProductID, exclude); err != nil {
		return nil, err
	}
	rows, err := listSupersedeParamRowsOn(ctx, tx, old, false)
	if err != nil {
		return nil, err
	}
	var cand mbspin.SupersedeCandidate
	cand.OldSpinCode = old.SpinCode
	applySupersedeParamRows(&cand, rows)
	p.TotalParamRows = cand.ParamRowsPointer + cand.ParamRowsTextOnly
	p.Warnings = cand.Warnings
	p.AffectedProducts = replaceProducts(rows)
	return p, nil
}

func replaceInfo(s supersedeSpin) mbspin.ReplaceSpinInfo {
	return mbspin.ReplaceSpinInfo{SpinID: s.SpinID, SpinCode: s.SpinCode, ShadeCode: strings.TrimSpace(s.ShadeCode), HeadID: s.HeadID, HeadCode: s.HeadCode}
}

// replaceProducts groups the param rows per product, locked ones included and flagged.
func replaceProducts(rows *supersedeParamRows) []mbspin.ReplaceAffectedProduct {
	idx := map[int64]int{}
	var out []mbspin.ReplaceAffectedProduct
	for _, list := range [][]supersedeParamRow{rows.Pointer, rows.TextOnly} {
		for _, r := range list {
			i, ok := idx[r.ProductSysID]
			if !ok {
				out = append(out, mbspin.ReplaceAffectedProduct{ProductSysID: r.ProductSysID, ProductCode: r.ProductCode, ProductName: r.ProductName, Locked: r.IsLocked})
				i = len(out) - 1
				idx[r.ProductSysID] = i
			}
			out[i].ParamRows++
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ProductCode < out[j].ProductCode })
	return out
}

// replaceNewNotReadyErr: a missing / deleted replacement spin is ErrNotFound (404); any other
// not-ready reason stays ErrReplaceNewNotReady (400). uuid.Nil is invalid input, not "missing".
func replaceNewNotReadyErr(ctx context.Context, tx *sql.Tx, newID uuid.UUID, reason string) error {
	if newID != uuid.Nil {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM mst_mb_spin WHERE mbs_id = $1 AND deleted_at IS NULL)`, newID).Scan(&exists); err != nil {
			return fmt.Errorf("check new spin: %w", err)
		}
		if !exists {
			return fmt.Errorf("%w: replacement spin", mbspin.ErrNotFound)
		}
	}
	return fmt.Errorf("%w: %s", mbspin.ErrReplaceNewNotReady, reason)
}

// replaceOldNotLiveErr: missing old spin -> ErrNotFound (404); superseded meanwhile ->
// ErrReplaceConflict joined with ErrReplaceOldNotLive (409); otherwise ErrReplaceOldNotLive (400).
func replaceOldNotLiveErr(ctx context.Context, tx *sql.Tx, oldID uuid.UUID) error {
	var superseded bool
	err := tx.QueryRowContext(ctx, `SELECT mbs_superseded_by_spin_id IS NOT NULL FROM mst_mb_spin WHERE mbs_id = $1 AND deleted_at IS NULL`, oldID).Scan(&superseded)
	if errors.Is(err, sql.ErrNoRows) {
		return mbspin.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("check old spin: %w", err)
	}
	if superseded {
		return fmt.Errorf("%w: %w", mbspin.ErrReplaceConflict, mbspin.ErrReplaceOldNotLive) // one-line toast
	}
	return mbspin.ErrReplaceOldNotLive
}
