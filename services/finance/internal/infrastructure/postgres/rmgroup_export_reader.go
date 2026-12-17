package postgres

import (
	"context"
	"fmt"
	"strings"

	appgroup "github.com/mutugading/goapps-backend/services/finance/internal/application/rmgroup"
)

var _ appgroup.ExportReader = (*RMGroupRepository)(nil)

// LatestExportPeriod returns the newest group cost period, "" when none.
func (r *RMGroupRepository) LatestExportPeriod(ctx context.Context) (string, error) {
	var p string
	err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(period), '') FROM cst_rm_cost WHERE rm_type = 'GROUP'`).Scan(&p)
	if err != nil {
		return "", fmt.Errorf("latest rm cost period: %w", err)
	}
	return p, nil
}

// ListExportRows reads heads + group cost + active items + item snapshot in one query.
// Heads without active items still yield one row (item columns NULL).
func (r *RMGroupRepository) ListExportRows(ctx context.Context, f appgroup.ExportFilter) ([]appgroup.ExportRow, error) {
	args := []any{f.Period}
	var where strings.Builder
	where.WriteString(` WHERE h.deleted_at IS NULL`)
	if len(f.GroupHeadIDs) > 0 {
		ids := make([]string, len(f.GroupHeadIDs))
		for i, id := range f.GroupHeadIDs {
			ids[i] = id.String()
		}
		args = append(args, "{"+strings.Join(ids, ",")+"}")
		fmt.Fprintf(&where, ` AND h.group_head_id = ANY(CAST($%d AS uuid[]))`, len(args))
	} else {
		if f.IsActive != nil {
			args = append(args, *f.IsActive)
			fmt.Fprintf(&where, ` AND h.is_active = $%d`, len(args))
		}
		if s := strings.TrimSpace(f.Search); s != "" {
			esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
			args = append(args, "%"+esc+"%")
			fmt.Fprintf(&where, ` AND (h.group_code || ' ' || h.group_name || ' ' || COALESCE(h.description, '')) ILIKE $%d`, len(args))
		}
	}

	q := `
		SELECT
		  h.group_head_id, h.group_code, h.group_name, COALESCE(h.description, ''),
		  c.cr_rate, c.sr_rate, c.pr_rate, c.cost_val, c.cost_mark,
		  c.marketing_freight_rate, c.marketing_duty_pct, c.marketing_default_value,
		  c.sp_rate, c.fp_rate, c.pp_rate,
		  COALESCE(d.item_code, ''), COALESCE(d.item_name, ''), COALESCE(d.grade_code, ''),
		  COALESCE(d.item_grade, ''), COALESCE(d.uom_code, ''),
		  cd.cons_val, cd.cons_qty, cd.cons_rate, cd.duty_pct, cd.freight_rate,
		  cd.stock_rate, cd.stock_qty, cd.po_rate, cd.po_qty, cd.fix_freight_rate,
		  cd.cons_duty_rate, cd.stock_duty_rate, cd.fix_duty_rate,
		  cd.cons_landed_cost, cd.stock_landed_cost, cd.fix_landed_cost,
		  s.last_po_dt1
		FROM cst_rm_group_head h
		LEFT JOIN cst_rm_cost c
		  ON c.group_head_id = h.group_head_id AND c.period = $1 AND c.rm_type = 'GROUP'
		LEFT JOIN cst_rm_group_detail d
		  ON d.group_head_id = h.group_head_id AND d.deleted_at IS NULL AND d.is_active = true
		LEFT JOIN cst_rm_cost_detail cd
		  ON cd.group_detail_id = d.group_detail_id AND cd.period = $1
		LEFT JOIN cst_item_cons_stk_po s
		  ON s.item_code = d.item_code
		 AND COALESCE(s.grade_code, '') = COALESCE(d.grade_code, '')
		 AND s.period = $1` + where.String() + `
		ORDER BY h.group_code, d.sort_order, d.item_code, d.grade_code`

	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query rm group export rows: %w", err)
	}
	defer closeRows(rows)

	var out []appgroup.ExportRow
	for rows.Next() {
		var x appgroup.ExportRow
		if err := rows.Scan(
			&x.GroupHeadID, &x.GroupCode, &x.GroupName, &x.GroupDesc,
			&x.ConsRate, &x.StoresRate, &x.PORate1, &x.CostVal, &x.CostMark,
			&x.MktFreightRate, &x.MktDutyPct, &x.MktDefaultValue,
			&x.SPRate, &x.FPRate, &x.PPRate,
			&x.ItemCode, &x.ItemName, &x.GradeCode, &x.GradeName, &x.UOM,
			&x.ConsVal, &x.ConsQty, &x.ItemConsRate, &x.DutyPct, &x.FreightRate,
			&x.StockRate, &x.StockQty, &x.PORate, &x.POQty, &x.FixFreightRate,
			&x.ConsDutyRate, &x.StockDutyRate, &x.FixDutyRate,
			&x.ConsLanded, &x.StockLanded, &x.FixLanded,
			&x.LastPODate1,
		); err != nil {
			return nil, fmt.Errorf("scan rm group export row: %w", err)
		}
		out = append(out, x)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rm group export rows: %w", err)
	}
	return out, nil
}
