package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductparameter"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

// Result statuses.
const (
	stApplied   = "APPLIED"
	stDryRun    = "DRYRUN_OK"
	stUnchanged = "UNCHANGED"
	stDrifted   = "SKIPPED_DRIFT"
	stResolved  = "SKIPPED_RESOLUTION_CHANGED"
	stLocked    = actionLocked
	stFailed    = "FAILED"
	stReverted  = "REVERTED"
	stRevSkip   = "REVERT_SKIPPED_DRIFT"
)

// resultRow is one cpp row change (or one skipped/failed product with empty cpp fields).
type resultRow struct {
	Status string
	postgres.ForceChange
	Message string
}

var resultHeader = []string{"product_sysid", "status", "cpp_value_id", "param_code", "old_existed", "old_text",
	"old_num", "old_spin_id", "old_filled_by", "new_text", "new_num", "new_spin_id", "message"}

// applyPlan relinks the RELINK rows (at most limit when > 0). Without commit nothing is
// written: every row is only re-validated (drift + resolution) and reported DRYRUN_OK.
// ps loads lazily so a dry-run needs no param lookup.
func applyPlan(ctx context.Context, st store, rs resolver, loadPS func(context.Context) (mbsourceautofill.ParamSet, error),
	rows []planRow, actor string, limit int, commit bool) ([]resultRow, error) {
	var todo []planRow
	for _, r := range rows {
		if r.Action == actionRelink {
			todo = append(todo, r)
		}
	}
	if limit > 0 && len(todo) > limit {
		todo = todo[:limit]
	}
	ids := make([]int64, 0, len(todo))
	mt := make([]mbsource.Target, 0, len(todo))
	for _, r := range todo {
		ids = append(ids, r.ProductSysID)
		mt = append(mt, mbsource.Target{ProductSysID: r.ProductSysID, Shade: r.Shade})
	}
	info, err := st.RelinkProductInfo(ctx, ids)
	if err != nil {
		return nil, err
	}
	resolved, err := rs.ResolveTargets(ctx, mt)
	if err != nil {
		return nil, fmt.Errorf("resolve targets: %w", err)
	}
	var ps mbsourceautofill.ParamSet
	if commit && len(todo) > 0 {
		if ps, err = loadPS(ctx); err != nil {
			return nil, err
		}
	}
	var out []resultRow
	for _, r := range todo {
		out = append(out, applyOne(ctx, st, ps, r, info[r.ProductSysID], resolved[r.ProductSysID], actor, commit)...)
	}
	return out, nil
}

func applyOne(ctx context.Context, st store, ps mbsourceautofill.ParamSet, r planRow, cur postgres.ProductInfo,
	res mbsource.Resolution, actor string, commit bool) []resultRow {
	one := func(status, msg string) []resultRow {
		return []resultRow{{Status: status, Message: msg, ForceChange: postgres.ForceChange{ProductSysID: r.ProductSysID}}}
	}
	curSpin := ""
	if cur.SpinID != nil {
		curSpin = cur.SpinID.String()
	}
	// pointer-less plan row (current_spin_id "") is valid: it must still be pointer-less.
	if curSpin != r.CurrentSpin || cur.OrionTxt != r.CurrentOrion {
		return one(stDrifted, "product no longer points at current_spin_id / text changed")
	}
	if res.SpinID == nil || res.SpinID.String() != r.NewSpin {
		return one(stResolved, "resolution no longer equals new_spin_id")
	}
	if !commit {
		return one(stDryRun, "")
	}
	release, err := st.LockShades(ctx, []string{mbsource.NormalizeShade(r.Shade)})
	if err != nil {
		return one(stFailed, "lock shade: "+err.Error())
	}
	defer release()
	changes, err := st.ApplyForceTaggedDetailed(ctx, ps, mbsourceautofill.Plan{ProductSysID: r.ProductSysID, Resolution: res},
		mbsource.FilledByAutoRelink, actor)
	switch {
	case errors.Is(err, costproductparameter.ErrProductLocked):
		return one(stLocked, "")
	case err != nil:
		return one(stFailed, err.Error())
	case len(changes) == 0:
		return one(stUnchanged, "")
	}
	out := make([]resultRow, 0, len(changes))
	for _, c := range changes {
		out = append(out, resultRow{Status: stApplied, ForceChange: c})
	}
	return out
}

// revertResults restores the APPLIED rows (reverse order) that still hold their after image.
func revertResults(ctx context.Context, st store, rows []resultRow, actor string, commit bool) []resultRow {
	out := make([]resultRow, 0, len(rows))
	for i := len(rows) - 1; i >= 0; i-- {
		r := rows[i]
		if r.Status != stApplied {
			continue
		}
		if !commit {
			out = append(out, resultRow{Status: stDryRun, ForceChange: r.ForceChange})
			continue
		}
		ok, err := st.RevertForceChange(ctx, r.ForceChange, actor)
		switch {
		case err != nil:
			out = append(out, resultRow{Status: stFailed, ForceChange: r.ForceChange, Message: err.Error()})
		case !ok:
			out = append(out, resultRow{Status: stRevSkip, ForceChange: r.ForceChange})
		default:
			out = append(out, resultRow{Status: stReverted, ForceChange: r.ForceChange})
		}
	}
	return out
}

func optStr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func writeResultCSV(w io.Writer, rows []resultRow) error {
	recs := make([][]string, 0, 1+len(rows))
	recs = append(recs, resultHeader)
	for _, r := range rows {
		num, spin := "", ""
		if r.OldNum != nil {
			num = strconv.FormatFloat(*r.OldNum, 'g', -1, 64)
		}
		newNum := ""
		if r.NewNum != nil {
			newNum = strconv.FormatFloat(*r.NewNum, 'g', -1, 64)
		}
		if r.OldSpinID != nil {
			spin = r.OldSpinID.String()
		}
		newSpin := ""
		if r.NewSpinID != nil {
			newSpin = r.NewSpinID.String()
		}
		recs = append(recs, []string{strconv.FormatInt(r.ProductSysID, 10), r.Status, strconv.FormatInt(r.CppValueID, 10),
			r.ParamCode, strconv.FormatBool(r.OldExisted), optStr(r.OldText), num, spin, r.OldFilledBy,
			optStr(r.NewText), newNum, newSpin, r.Message})
	}
	return csv.NewWriter(w).WriteAll(recs)
}

// readResultCSV parses a result CSV; empty text/num/spin cells read back as nil. (A stored
// empty-string text is indistinguishable from NULL here; MB source rows never hold one.)
func readResultCSV(r io.Reader) ([]resultRow, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read result csv: %w", err)
	}
	if len(recs) == 0 || len(recs[0]) != len(resultHeader) || recs[0][0] != resultHeader[0] {
		return nil, errors.New("result csv: bad header")
	}
	out := make([]resultRow, 0, len(recs))
	for i, f := range recs[1:] {
		if len(f) != len(resultHeader) {
			return nil, fmt.Errorf("result csv line %d: %d fields", i+2, len(f))
		}
		row, err := parseResultFields(f)
		if err != nil {
			return nil, fmt.Errorf("result csv line %d: %w", i+2, err)
		}
		out = append(out, row)
	}
	return out, nil
}

func parseResultFields(f []string) (resultRow, error) {
	var r resultRow
	var err error
	if r.ProductSysID, err = strconv.ParseInt(f[0], 10, 64); err != nil {
		return r, err
	}
	r.Status, r.Message, r.ParamCode, r.OldFilledBy = f[1], f[12], f[3], f[8]
	if f[2] != "" {
		if r.CppValueID, err = strconv.ParseInt(f[2], 10, 64); err != nil {
			return r, err
		}
	}
	r.OldExisted = f[4] == "true"
	r.OldText, r.NewText = strPtr(f[5]), strPtr(f[9])
	if r.OldNum, err = numPtr(f[6]); err != nil {
		return r, err
	}
	if r.NewNum, err = numPtr(f[10]); err != nil {
		return r, err
	}
	if r.OldSpinID, err = parseUUIDPtr(f[7]); err != nil {
		return r, err
	}
	r.NewSpinID, err = parseUUIDPtr(f[11])
	return r, err
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func numPtr(s string) (*float64, error) {
	if s == "" {
		return nil, nil //nolint:nilnil // empty CSV cell = NULL
	}
	v, err := strconv.ParseFloat(s, 64)
	return &v, err
}
