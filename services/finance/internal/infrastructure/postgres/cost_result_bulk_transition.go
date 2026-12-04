package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costcalc"
)

var _ costcalc.ResultBulkTransitioner = (*CostResultRepository)(nil)

// bulkTransitionSets maps a target status to its SET list; approve also stamps
// the cpc_approved_* trail, mirroring approveFromVerifiedQuery.
var bulkTransitionSets = map[string]string{
	"VERIFIED": `cpc_status = 'VERIFIED', cpc_verified_at = now(), cpc_verified_by = %[1]s`,
	"APPROVED": `cpc_status = 'APPROVED', cpc_verified_at = now(), cpc_verified_by = %[1]s,
	             cpc_approved_at = now(), cpc_approved_by = %[1]s`,
}

// bulkTransitionEvents is the cost_audit_log event per target status (same
// shape the single-row handlers emit through auditadapter.CostCalcEmitter).
var bulkTransitionEvents = map[string]string{
	"VERIFIED": "COST_RESULT_VERIFIED",
	"APPROVED": "COST_RESULT_APPROVED",
}

// BulkTransitionByFilter moves every row matching f (Status forced to from) to
// status to in one transaction and one statement: rows are locked FOR UPDATE,
// MB rows stay untouched and are only counted (MB Push to Head approves them),
// ACTUAL rows of a locked period stay untouched and are reported,
// and one cost_audit_log row is written per transitioned row. The period lock
// is read FOR SHARE inside the same transaction, as in MarkVerified.
func (r *CostResultRepository) BulkTransitionByFilter(
	ctx context.Context, f costcalc.ResultListFilter, from, to, by string, maxFailures int,
) (costcalc.BulkTransitionOutcome, error) {
	var out costcalc.BulkTransitionOutcome
	set, ok := bulkTransitionSets[to]
	if !ok || f.Period == "" || from == "" || by == "" {
		return out, fmt.Errorf("bulk transition %s->%s: invalid arguments", from, to)
	}
	f.Status = from
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		locked, err := IsPeriodLockedForShare(ctx, tx, f.Period, string(costcalc.CalcTypeActual))
		if err != nil {
			return err
		}
		whereSQL, args := cpcListWhere(f, f.Period)
		n := len(args)
		args = append(args, locked, by, bulkTransitionEvents[to], maxFailures, from)
		pLocked, pBy, pEvt, pMax, pFrom := n+1, n+2, n+3, n+4, n+5
		//nolint:gosec // G201: fixed SQL fragments (cpcListWhere, bulkTransitionSets, whitelisted to); values bound as $n placeholders
		q := fmt.Sprintf(`
WITH sel AS (
	SELECT cpc.cpc_cost_id, COALESCE(cpm.cpm_product_code, '') AS code,
	       COALESCE(pt.cpt_type_code = 'MB', false) AS is_mb,
	       ($%[1]d::boolean AND cpc.cpc_calculation_type = 'ACTUAL') AS is_locked
	  FROM cst_product_cost cpc
	  LEFT JOIN cost_product_master cpm ON cpm.cpm_product_sys_id = cpc.cpc_product_sys_id
	  LEFT JOIN cost_erp_item cei ON cei.cei_item_code = cpm.cpm_erp_item_code
	  LEFT JOIN cost_product_type pt ON pt.cpt_type_id = cpm.cpm_product_type_id
	%[5]s
	   FOR UPDATE OF cpc
), upd AS (
	UPDATE cst_product_cost c
	   SET %[6]s
	  FROM sel
	 WHERE c.cpc_cost_id = sel.cpc_cost_id AND c.cpc_status = $%[8]d AND NOT sel.is_mb AND NOT sel.is_locked
	RETURNING c.cpc_cost_id
), aud AS (
	INSERT INTO cost_audit_log (cal_entity_type, cal_entity_id, cal_operation, cal_after_data, cal_user_id, cal_performed_at)
	SELECT 'COST_RESULT', u.cpc_cost_id, 'STATUS_CHANGE',
	       jsonb_build_object('event_type', $%[3]d::text,
	                          'message', 'cost ' || u.cpc_cost_id || ' ' || lower(%[7]s) || ' (bulk)'),
	       $%[2]d, now()
	  FROM upd u
)
SELECT (SELECT count(*) FROM upd),
       (SELECT count(*) FROM sel WHERE NOT is_mb AND is_locked),
       (SELECT count(*) FROM sel WHERE is_mb),
       COALESCE((SELECT jsonb_agg(jsonb_build_object('id', s.cpc_cost_id, 'code', s.code))
                   FROM (SELECT * FROM sel WHERE NOT is_mb AND is_locked ORDER BY cpc_cost_id LIMIT $%[4]d) s), '[]')`,
			pLocked, pBy, pEvt, pMax, whereSQL, fmt.Sprintf(set, fmt.Sprintf("$%d", pBy)), fmt.Sprintf("'%s'", to), pFrom)
		var failuresJSON []byte
		if err := tx.QueryRowContext(ctx, q, args...).Scan(&out.OK, &out.Failed, &out.SkippedMB, &failuresJSON); err != nil {
			return fmt.Errorf("bulk transition %s->%s: %w", from, to, err)
		}
		var rows []struct {
			ID   int64  `json:"id"`
			Code string `json:"code"`
		}
		if err := json.Unmarshal(failuresJSON, &rows); err != nil {
			return fmt.Errorf("bulk transition failures: %w", err)
		}
		for _, x := range rows {
			out.Failures = append(out.Failures, costcalc.BulkTransitionFailure{CostID: x.ID, ProductCode: x.Code, Locked: true})
		}
		return nil
	})
	if err != nil {
		return costcalc.BulkTransitionOutcome{}, err
	}
	return out, nil
}
