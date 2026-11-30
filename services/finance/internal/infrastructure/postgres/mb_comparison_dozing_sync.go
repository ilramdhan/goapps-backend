package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"

	fill "github.com/mutugading/goapps-backend/services/finance/internal/application/mbcomparisonfill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbspin"
)

// MBComparisonDozingSync is the DB adapter of `mb-comparison-fill dozing-sync`: it writes only
// cost_product_parameter MB_SP_DOZING (via writeCPP) from the spin the MB_SP_CODE pointer names.
type MBComparisonDozingSync struct{ db *DB }

var _ fill.DozingStore = (*MBComparisonDozingSync)(nil)

// NewMBComparisonDozingSync creates the adapter.
func NewMBComparisonDozingSync(db *DB) *MBComparisonDozingSync {
	return &MBComparisonDozingSync{db: db}
}

// dozingScopeSQL: every product (active or not) with an MB_SP_DOZING CPP or CAPP row, plus its
// MB_SP_CODE spin pointer. $1 = product sysids (empty = all), $2 = spin ids (empty = all).
const dozingScopeSQL = `
	SELECT m.cpm_product_sys_id, COALESCE(m.cpm_erp_item_code, ''), COALESCE(m.cpm_shade_code, ''), m.cpm_is_active, m.cpm_is_locked,
	       COALESCE(CAST(code.cpp_value_mb_spin_id AS text), ''),
	       doz.cpp_product_sys_id IS NOT NULL, COALESCE(CAST(doz.cpp_value_numeric AS text), doz.cpp_value_text, '')
	  FROM cost_product_master m
	  JOIN mst_parameter pd ON pd.param_code = 'MB_SP_DOZING' AND pd.deleted_at IS NULL
	  JOIN mst_parameter pc ON pc.param_code = 'MB_SP_CODE' AND pc.deleted_at IS NULL
	  LEFT JOIN cost_product_parameter doz ON doz.cpp_product_sys_id = m.cpm_product_sys_id AND doz.cpp_param_id = pd.id
	  LEFT JOIN cost_product_parameter code ON code.cpp_product_sys_id = m.cpm_product_sys_id AND code.cpp_param_id = pc.id
	 WHERE (doz.cpp_product_sys_id IS NOT NULL OR EXISTS (SELECT 1 FROM cost_product_applicable_param a
	         WHERE a.capp_product_sys_id = m.cpm_product_sys_id AND a.capp_param_id = pd.id))
	   AND (cardinality(CAST($1 AS bigint[])) = 0 OR m.cpm_product_sys_id = ANY(CAST($1 AS bigint[])))
	   AND (cardinality(CAST($2 AS uuid[])) = 0 OR code.cpp_value_mb_spin_id = ANY(CAST($2 AS uuid[])))
	 ORDER BY m.cpm_product_sys_id`

// Candidates reads the scope and hydrates each pointed spin, in a read-only tx.
func (m *MBComparisonDozingSync) Candidates(ctx context.Context, f fill.DozingFilter) (out []fill.DozingRow, err error) {
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, fmt.Errorf("begin read-only tx: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) && err == nil {
			err = fmt.Errorf("rollback: %w", rbErr)
		}
	}()
	if out, err = dozingScope(ctx, tx, f); err != nil {
		return nil, err
	}
	spins := map[string]*mbspin.Entity{}
	for i := range out {
		if err = hydrateDozingSpin(ctx, tx, &out[i], spins); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func dozingScope(ctx context.Context, tx *sql.Tx, f fill.DozingFilter) ([]fill.DozingRow, error) {
	pids, sids := f.ProductIDs, f.SpinIDs
	if pids == nil {
		pids = []int64{}
	}
	if sids == nil {
		sids = []string{}
	}
	rs, err := tx.QueryContext(ctx, dozingScopeSQL, pq.Array(pids), pq.Array(sids))
	if err != nil {
		return nil, fmt.Errorf("query dozing scope: %w", err)
	}
	defer closeRows(rs)
	var out []fill.DozingRow
	for rs.Next() {
		var r fill.DozingRow
		if err = rs.Scan(&r.ProductID, &r.Item, &r.Shade, &r.ProductActive, &r.Locked, &r.SpinID, &r.OldExisted, &r.Old); err != nil {
			return nil, fmt.Errorf("scan dozing scope: %w", err)
		}
		out = append(out, r)
	}
	return out, finishRows(rs)
}

// loadDozingSpin returns nil (no error) when the spin does not exist or is deleted.
func loadDozingSpin(ctx context.Context, q supersedeQuerier, id string) (*mbspin.Entity, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, nil //nolint:nilnil,nilerr // unparsable pointer = spin not found
	}
	e, err := loadSpinForRepointOn(ctx, q, uid)
	if errors.Is(err, mbspin.ErrNotFound) {
		return nil, nil //nolint:nilnil // not found is a SKIP reason, not an error
	}
	return e, err
}

// dozingTarget is the effective LDR used by Lookup Sync for MB_SP_DOZING (nil = reader empty).
func dozingTarget(e *mbspin.Entity) *float64 {
	if v, ok := mbspin.NumericFillReaders["mbs_run_ldr_pct"](e); ok {
		return &v
	}
	return nil
}

func spinLive(e *mbspin.Entity) bool { return e.IsActive() && !e.IsSuperseded() }

func hydrateDozingSpin(ctx context.Context, tx *sql.Tx, r *fill.DozingRow, cache map[string]*mbspin.Entity) error {
	if r.SpinID == "" {
		return nil
	}
	e, seen := cache[r.SpinID]
	if !seen {
		var err error
		if e, err = loadDozingSpin(ctx, tx, r.SpinID); err != nil {
			return err
		}
		cache[r.SpinID] = e
	}
	if e == nil {
		return nil
	}
	r.SpinFound, r.SpinActive = true, spinLive(e)
	if o := e.OrionItemCode(); o != nil {
		r.SpinOrion = *o
	}
	r.RunLDR, r.Calc, r.Adj, r.Target = e.MBSRunLdrPct(), e.LDRCalculatedPct(), e.LDRAdjustmentPct(), dozingTarget(e)
	return nil
}

// ApplyBatch writes the rows in one tx (savepoint per row). commit=false rolls the tx back.
func (m *MBComparisonDozingSync) ApplyBatch(ctx context.Context, actor string, rows []fill.DozingRow, commit bool) (out []fill.DozingResult, err error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) && err == nil {
			err = fmt.Errorf("rollback: %w", rbErr)
		}
	}()
	ids, err := paramIDs(ctx, tx)
	if err != nil {
		return nil, err
	}
	okRes := fill.ResultApplied
	if !commit {
		okRes = fill.ResultWouldApply
	}
	for _, r := range rows {
		rr, rerr := m.applyRowSP(ctx, tx, actor, r, ids, okRes)
		if rerr != nil {
			return nil, rerr
		}
		out = append(out, rr)
	}
	if !commit {
		return out, rollbackIgnoringDone(tx)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return out, nil
}

func (m *MBComparisonDozingSync) applyRowSP(ctx context.Context, tx *sql.Tx, actor string, r fill.DozingRow, ids map[string]string, okRes string) (fill.DozingResult, error) {
	rr := fill.DozingResult{DozingRow: r, Result: okRes}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT doz_sp"); err != nil {
		return rr, fmt.Errorf("savepoint: %w", err)
	}
	reason, werr := applyDozingRow(ctx, tx, actor, r, ids)
	if werr != nil && reason == "" {
		reason = werr.Error()
	}
	switch reason {
	case "":
	case reasonAlreadyTarget:
		rr.Result, rr.Detail = fill.ResultAlreadyApplied, reason
	default:
		rr.Result, rr.Detail = fill.ResultFailed, reason
		if _, err := tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT doz_sp"); err != nil {
			return rr, fmt.Errorf("rollback to savepoint: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, "RELEASE SAVEPOINT doz_sp"); err != nil {
		return rr, fmt.Errorf("release savepoint: %w", err)
	}
	return rr, nil
}

// dozingGuard: live MB_SP_DOZING == plan old, pointer == plan spin, spin live and its target == plan new.
func dozingGuard(ctx context.Context, tx *sql.Tx, r fill.DozingRow, ids map[string]string) (string, error) {
	cur, has, err := readCPP(ctx, tx, r.ProductID, ids[fill.DozingParam])
	if err != nil {
		return "", err
	}
	if has && fill.DozingEqual(cur, r.New) {
		return reasonAlreadyTarget, nil
	}
	if has != r.OldExisted || !fill.DozingEqual(cur, r.Old) {
		return reasonChangedSincePlan + ":" + fill.DozingParam, nil
	}
	ptr, err := readSpinPtr(ctx, tx, r.ProductID, ids["MB_SP_CODE"])
	if err != nil {
		return "", err
	}
	if !strings.EqualFold(ptr, r.SpinID) {
		return reasonChangedSincePlan + ":spin_ptr", nil
	}
	e, err := loadDozingSpin(ctx, tx, r.SpinID)
	if err != nil {
		return "", err
	}
	if e == nil || !spinLive(e) {
		return reasonChangedSincePlan + ":spin", nil
	}
	if t := dozingTarget(e); t == nil || !fill.DozingEqual(fill.DozingValue(*t), r.New) {
		return reasonChangedSincePlan + ":spin_ldr", nil
	}
	return "", nil
}

func applyDozingRow(ctx context.Context, tx *sql.Tx, actor string, r fill.DozingRow, ids map[string]string) (string, error) {
	if reason, err := lockProduct(ctx, tx, r.ProductID); reason != "" || err != nil {
		return reason, err
	}
	if reason, err := dozingGuard(ctx, tx, r, ids); reason != "" || err != nil {
		return reason, err
	}
	return "", writeCPP(ctx, tx, actor, r.ProductID, fill.DozingParam, ids[fill.DozingParam], r.New)
}

// Revert restores MB_SP_DOZING in its own tx, only while it still equals the after-image (r.New).
func (m *MBComparisonDozingSync) Revert(ctx context.Context, actor string, r fill.DozingResult) (res fill.DozingResult, err error) {
	res = r
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return r, fmt.Errorf("begin tx: %w", err)
	}
	defer func() {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) && err == nil {
			err = fmt.Errorf("rollback: %w", rbErr)
		}
	}()
	ids, err := paramIDs(ctx, tx)
	if err != nil {
		return r, err
	}
	reason, err := lockProduct(ctx, tx, r.ProductID)
	if err != nil {
		return r, err
	}
	if reason == fill.DozingProductLocked || reason == "product_not_found" {
		res.Result, res.Detail = fill.ResultFailed, reason
		return res, nil
	}
	if res.Result, res.Detail, err = revertDozingRow(ctx, tx, actor, r.DozingRow, ids[fill.DozingParam]); err != nil {
		return r, err
	}
	if err = tx.Commit(); err != nil {
		return r, fmt.Errorf("commit: %w", err)
	}
	return res, nil
}

// revertDozingRow restores old only while live == new; returns the result + detail.
func revertDozingRow(ctx context.Context, tx *sql.Tx, actor string, r fill.DozingRow, paramID string) (string, string, error) {
	cur, has, err := readCPP(ctx, tx, r.ProductID, paramID)
	if err != nil {
		return "", "", err
	}
	switch {
	case has && fill.DozingEqual(cur, r.New):
		return fill.ResultReverted, "", restoreDozing(ctx, tx, actor, r, paramID)
	case has == r.OldExisted && fill.DozingEqual(cur, r.Old):
		return fill.ResultAlready, "", nil
	}
	return fill.ResultChanged, "live=" + cur, nil
}

// restoreDozing puts the old value back. RevertDozing only passes rows with an existing positive
// numeric old (dozingRevertable), so this never clears or deletes a value.
func restoreDozing(ctx context.Context, tx *sql.Tx, actor string, r fill.DozingRow, paramID string) error {
	return restoreCPP(ctx, tx, actor, r.ProductID, fill.DozingParam, paramID, r.Old, true)
}
