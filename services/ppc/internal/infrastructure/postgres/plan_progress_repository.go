package postgres

import (
	"context"
	"fmt"

	"github.com/lib/pq"

	"github.com/mutugading/goapps-backend/services/ppc/internal/domain/planitem"
)

// PlanProgressRepository reads plan-item and demand progress from MLR actuals
// (PL006, PLD-04; SPG transferred kg since PL010, PLD-05). Everything is derived
// from v_mlr_actual_allocation at read time, so a re-match or pin/unpin (PL005)
// is reflected immediately.
type PlanProgressRepository struct {
	db *DB
}

// NewPlanProgressRepository builds the progress repository.
func NewPlanProgressRepository(db *DB) *PlanProgressRepository {
	return &PlanProgressRepository{db: db}
}

// ListPlanItemProgress returns actual vs target for the given plan items, plus
// the MLR currently running for each (latest status-5 MLR linked to the item,
// "currently running" context for the Gantt). Unknown ids are omitted.
func (r *PlanProgressRepository) ListPlanItemProgress(
	ctx context.Context, planItemIDs []int64,
) ([]planitem.PlanItemProgress, error) {
	if len(planItemIDs) == 0 {
		return nil, nil
	}
	const q = `
		SELECT ppi.ppi_id, ppi.ppi_qty_target,
		       COALESCE((SELECT SUM(v.mpa_qty_bobbin) FROM v_mlr_actual_allocation v
		                 WHERE v.plan_item_id = ppi.ppi_id), 0),
		       COALESCE(run.mes_machine_no, ''), COALESCE(run.mes_lot_no, '')
		FROM production_plan_item ppi
		LEFT JOIN LATERAL (
		    SELECT s.mes_machine_no, s.mes_lot_no
		    FROM mlr_entry_staging s
		    WHERE s.mes_plan_item_id = ppi.ppi_id
		      AND s.mes_status = '5'
		      AND s.mes_match_status IN ('MATCHED', 'PINNED')
		    ORDER BY s.mes_date DESC, s.mes_submit_mlr_at DESC NULLS LAST, s.mes_sys_id DESC
		    LIMIT 1
		) run ON TRUE
		WHERE ppi.ppi_id = ANY($1)
		ORDER BY ppi.ppi_id`
	rows, err := r.db.QueryContext(ctx, q, pq.Array(planItemIDs))
	if err != nil {
		return nil, fmt.Errorf("list plan item progress: %w", err)
	}
	defer closeRows(rows)

	var out []planitem.PlanItemProgress
	for rows.Next() {
		var p planitem.PlanItemProgress
		if err := rows.Scan(&p.PlanItemID, &p.QtyTarget, &p.QtyActual, &p.RunningMachineNo, &p.RunningLotNo); err != nil {
			return nil, fmt.Errorf("scan plan item progress: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate plan item progress: %w", err)
	}
	return out, nil
}

// ListDemandProgress returns actual vs original qty for the given demands, summing
// the MLR actuals of their FG_DELIVERY plan items. Unknown ids are omitted.
func (r *PlanProgressRepository) ListDemandProgress(
	ctx context.Context, demandIDs []int64,
) ([]planitem.DemandProgress, error) {
	if len(demandIDs) == 0 {
		return nil, nil
	}
	const q = `
		SELECT d.pd_id, d.pd_qty_original,
		       COALESCE((SELECT SUM(v.mpa_qty_bobbin)
		                 FROM v_mlr_actual_allocation v
		                 JOIN production_plan_item ppi ON ppi.ppi_id = v.plan_item_id
		                 WHERE ppi.ppi_demand_id = d.pd_id AND ppi.ppi_type = 'FG_DELIVERY'), 0)
		FROM production_demand d
		WHERE d.pd_id = ANY($1)
		ORDER BY d.pd_id`
	rows, err := r.db.QueryContext(ctx, q, pq.Array(demandIDs))
	if err != nil {
		return nil, fmt.Errorf("list demand progress: %w", err)
	}
	defer closeRows(rows)

	var out []planitem.DemandProgress
	for rows.Next() {
		var p planitem.DemandProgress
		if err := rows.Scan(&p.DemandID, &p.QtyTarget, &p.QtyActual); err != nil {
			return nil, fmt.Errorf("scan demand progress: %w", err)
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate demand progress: %w", err)
	}
	return out, nil
}

// SummarizeUnallocated counts MLR actuals dated in [from, to] that reached no plan
// item, grouped by reason, so unmatched lots stay visible instead of vanishing.
func (r *PlanProgressRepository) SummarizeUnallocated(
	ctx context.Context, from, to string,
) ([]planitem.UnallocatedActual, error) {
	const q = `
		SELECT alloc_reason, COUNT(*), COALESCE(SUM(mpa_qty_bobbin), 0)
		FROM v_mlr_actual_allocation
		WHERE alloc_status = 'UNMATCHED' AND mpa_date BETWEEN $1::DATE AND $2::DATE
		GROUP BY alloc_reason
		ORDER BY alloc_reason`
	rows, err := r.db.QueryContext(ctx, q, from, to)
	if err != nil {
		return nil, fmt.Errorf("summarize unallocated mlr actuals: %w", err)
	}
	defer closeRows(rows)

	var out []planitem.UnallocatedActual
	for rows.Next() {
		var u planitem.UnallocatedActual
		if err := rows.Scan(&u.Reason, &u.Rows, &u.QtyBobbin); err != nil {
			return nil, fmt.Errorf("scan unallocated mlr actual: %w", err)
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate unallocated mlr actuals: %w", err)
	}
	return out, nil
}
