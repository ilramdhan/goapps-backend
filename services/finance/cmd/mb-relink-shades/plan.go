package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/application/mbsourceautofill"
	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
	"github.com/mutugading/goapps-backend/services/finance/internal/infrastructure/postgres"
)

const (
	actionRelink    = "RELINK"
	actionNotNeeded = "NOT_NEEDED"
	actionNone      = "NONE"
	actionLocked    = "LOCKED" // never planned (locked products are not listed); set by apply
	batchSize       = 500
)

// store is the persistence the tool needs (implemented by *postgres.MBSourceAutoFillStore).
type store interface {
	AllRelinkShades(ctx context.Context) ([]string, error)
	ListTargetsByShades(ctx context.Context, shades []string) ([]mbsourceautofill.Target, error)
	RelinkProductInfo(ctx context.Context, ids []int64) (map[int64]postgres.ProductInfo, error)
	LockShades(ctx context.Context, shades []string) (func(), error)
	ApplyForceTaggedDetailed(ctx context.Context, ps mbsourceautofill.ParamSet, plan mbsourceautofill.Plan, filledBy, actor string) ([]postgres.ForceChange, error)
	RevertForceChange(ctx context.Context, c postgres.ForceChange, actor string) (bool, error)
}

type resolver interface {
	ResolveTargets(ctx context.Context, targets []mbsource.Target) (map[int64]mbsource.Resolution, error)
}

// planRow is one line of the plan CSV.
type planRow struct {
	ProductSysID int64
	ProductCode  string
	Shade        string
	CurrentSpin  string
	CurrentOrion string
	CurrentLive  bool
	NewSpin      string
	NewOrion     string
	Source       string
	Action       string
}

var planHeader = []string{"product_sysid", "product_code", "shade", "current_spin_id", "current_orion",
	"current_live", "new_spin_id", "new_orion", "source", "action"}

// buildPlan classifies every target with the SAME rule RelinkShades uses
// (mbsourceautofill.ClassifyRelink). shades empty = all eligible shades.
func buildPlan(ctx context.Context, st store, rs resolver, shades []string) ([]planRow, error) {
	if len(shades) == 0 {
		var err error
		if shades, err = st.AllRelinkShades(ctx); err != nil {
			return nil, err
		}
	}
	var out []planRow
	for i := 0; i < len(shades); i += 100 {
		targets, err := st.ListTargetsByShades(ctx, shades[i:min(i+100, len(shades))])
		if err != nil {
			return nil, err
		}
		for j := 0; j < len(targets); j += batchSize {
			rows, err := planBatch(ctx, st, rs, targets[j:min(j+batchSize, len(targets))])
			if err != nil {
				return nil, err
			}
			out = append(out, rows...)
		}
	}
	return out, nil
}

func planBatch(ctx context.Context, st store, rs resolver, batch []mbsourceautofill.Target) ([]planRow, error) {
	mt := make([]mbsource.Target, 0, len(batch))
	ids := make([]int64, 0, len(batch))
	for _, t := range batch {
		mt = append(mt, mbsource.Target{ProductSysID: t.ProductSysID, Shade: t.Shade})
		ids = append(ids, t.ProductSysID)
	}
	resolved, err := rs.ResolveTargets(ctx, mt)
	if err != nil {
		return nil, fmt.Errorf("resolve targets: %w", err)
	}
	info, err := st.RelinkProductInfo(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]planRow, 0, len(batch))
	for _, t := range batch {
		res, ok := resolved[t.ProductSysID]
		r := planRow{ProductSysID: t.ProductSysID, ProductCode: info[t.ProductSysID].Code, Shade: t.Shade,
			CurrentOrion: info[t.ProductSysID].OrionTxt, CurrentLive: t.CurrentLive}
		t.CurrentText = r.CurrentOrion // the plan reads the text via RelinkProductInfo
		if t.CurrentSpinID != nil {
			r.CurrentSpin = t.CurrentSpinID.String()
		}
		if ok {
			r.NewOrion, r.Source = res.SPCode, res.Source
			if res.SpinID != nil {
				r.NewSpin = res.SpinID.String()
			}
		}
		switch mbsourceautofill.ClassifyRelink(t, res, ok) {
		case mbsourceautofill.RelinkDo:
			r.Action = actionRelink
		case mbsourceautofill.RelinkNotNeeded:
			r.Action = actionNotNeeded
		default:
			r.Action = actionNone
		}
		out = append(out, r)
	}
	return out, nil
}

func writePlanCSV(w io.Writer, rows []planRow) error {
	recs := make([][]string, 0, 1+len(rows))
	recs = append(recs, planHeader)
	for _, r := range rows {
		recs = append(recs, []string{strconv.FormatInt(r.ProductSysID, 10), r.ProductCode, r.Shade, r.CurrentSpin,
			r.CurrentOrion, strconv.FormatBool(r.CurrentLive), r.NewSpin, r.NewOrion, r.Source, r.Action})
	}
	return csv.NewWriter(w).WriteAll(recs)
}

func readPlanCSV(r io.Reader) ([]planRow, error) {
	recs, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read plan csv: %w", err)
	}
	if len(recs) == 0 || len(recs[0]) != len(planHeader) || recs[0][0] != planHeader[0] {
		return nil, fmt.Errorf("plan csv: bad header")
	}
	out := make([]planRow, 0, len(recs)-1)
	for i, f := range recs[1:] {
		if len(f) != len(planHeader) {
			return nil, fmt.Errorf("plan csv line %d: %d fields", i+2, len(f))
		}
		id, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("plan csv line %d: product_sysid: %w", i+2, err)
		}
		live := f[5] == "true"
		out = append(out, planRow{id, f[1], f[2], f[3], f[4], live, f[6], f[7], f[8], f[9]})
	}
	return out, nil
}

func parseUUIDPtr(s string) (*uuid.UUID, error) {
	if s == "" {
		return nil, nil //nolint:nilnil // empty CSV cell = NULL
	}
	u, err := uuid.Parse(s)
	if err != nil {
		return nil, err
	}
	return &u, nil
}
