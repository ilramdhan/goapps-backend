package postgres

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/google/uuid"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbdozing"
)

// MBDozingImpactRepository implements mbdozing.ImpactRepository.
//
// READ-ONLY (user decision K-18): this repository issues SELECT statements only.
// It deliberately exposes no write method — freezing a new dozing value onto
// products belongs to P8.
type MBDozingImpactRepository struct{ db *DB }

// NewMBDozingImpactRepository constructs the repository.
func NewMBDozingImpactRepository(db *DB) *MBDozingImpactRepository {
	return &MBDozingImpactRepository{db: db}
}

var _ mbdozing.ImpactRepository = (*MBDozingImpactRepository)(nil)

// defaultImpactLimit is used when the caller passes a non-positive limit.
const defaultImpactLimit = 20

// maxImpactLimit caps the number of rows a single preview may return, matching
// the proto-level bound on PreviewDozingImpactRequest.limit.
const maxImpactLimit = 200

// impactRowsQuery selects the affected products.
//
// A product is "affected" when its MB_SP_CODE parameter value references the spin
// (see the two WHERE clauses below) — that is the parameter bound to the MB_SPIN lookup
// master (migration 000407, PART 2). The frozen dozing is read from the sibling
// MB_SP_DOZING parameter value on the same product and stays NULL when absent;
// it is never defaulted.
const impactRowsSelect = `
SELECT m.cpm_product_sys_id,
       m.cpm_product_code,
       m.cpm_product_name,
       m.cpm_is_locked,
       d.cpp_value_numeric::float8 AS frozen_dozing
FROM cost_product_parameter c
JOIN mst_parameter p
       ON p.id = c.cpp_param_id
      AND p.param_code = 'MB_SP_CODE'
      AND p.deleted_at IS NULL
JOIN cost_product_master m
       ON m.cpm_product_sys_id = c.cpp_product_sys_id
LEFT JOIN mst_parameter pd
       ON pd.param_code = 'MB_SP_DOZING'
      AND pd.deleted_at IS NULL
LEFT JOIN cost_product_parameter d
       ON d.cpp_product_sys_id = m.cpm_product_sys_id
      AND d.cpp_param_id = pd.id`

const impactRowsOrder = `
ORDER BY m.cpm_is_locked DESC, m.cpm_product_code
LIMIT $2`

// impactTotalsQuery counts every affected product, ignoring the row limit.
const impactTotalsSelect = `
SELECT COUNT(*)                                             AS total_affected,
       COUNT(*) FILTER (WHERE m.cpm_is_locked)              AS total_locked
FROM cost_product_parameter c
JOIN mst_parameter p
       ON p.id = c.cpp_param_id
      AND p.param_code = 'MB_SP_CODE'
      AND p.deleted_at IS NULL
JOIN cost_product_master m
       ON m.cpm_product_sys_id = c.cpp_product_sys_id`

// impactByCodeWhere matches the stored MB_SP_CODE text against an ORION code.
const impactByCodeWhere = `
WHERE c.cpp_value_text = $1`

// impactBySpinWhere mirrors the lookup sync (writeLookupSyncMasterRef + resolveMBSpinRow):
// the permanent spin pointer wins; a pointer-less row matches by spin id text, or by the
// ORION code only while no other live spin shares it.
const impactBySpinWhere = `
WHERE (c.cpp_value_mb_spin_id = $1
   OR (c.cpp_value_mb_spin_id IS NULL AND (
          c.cpp_value_text = CAST($1 AS text)
       OR c.cpp_value_text = (
              SELECT s.mbs_orion_item_code FROM mst_mb_spin s
              WHERE s.mbs_id = $1 AND s.deleted_at IS NULL AND s.mbs_orion_item_code <> ''
                AND NOT EXISTS (
                      SELECT 1 FROM mst_mb_spin o
                      WHERE o.mbs_orion_item_code = s.mbs_orion_item_code
                        AND o.mbs_id <> s.mbs_id AND o.deleted_at IS NULL)))))`

// ImpactBySpin returns up to limit affected products plus the un-truncated totals.
func (r *MBDozingImpactRepository) ImpactBySpin(ctx context.Context, orionItemCode string, limit int) ([]mbdozing.ImpactRow, mbdozing.Totals, error) {
	return r.impact(ctx, impactByCodeWhere, orionItemCode, limit)
}

// ImpactBySpinID implements mbdozing.ImpactRepository.
func (r *MBDozingImpactRepository) ImpactBySpinID(ctx context.Context, spinID uuid.UUID, limit int) ([]mbdozing.ImpactRow, mbdozing.Totals, error) {
	return r.impact(ctx, impactBySpinWhere, spinID, limit)
}

// impact runs the totals and rows queries for one of the fixed WHERE clauses above.
func (r *MBDozingImpactRepository) impact(ctx context.Context, where string, key any, limit int) ([]mbdozing.ImpactRow, mbdozing.Totals, error) {
	if limit <= 0 {
		limit = defaultImpactLimit
	}
	if limit > maxImpactLimit {
		limit = maxImpactLimit
	}

	var totals mbdozing.Totals
	if err := r.db.QueryRowContext(ctx, impactTotalsSelect+where, key).
		Scan(&totals.TotalAffected, &totals.TotalLocked); err != nil {
		return nil, mbdozing.Totals{}, fmt.Errorf("mb_dozing_impact_repository: totals: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, impactRowsSelect+where+impactRowsOrder, key, limit)
	if err != nil {
		return nil, mbdozing.Totals{}, fmt.Errorf("mb_dozing_impact_repository: rows: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil {
			_ = cerr
		}
	}()

	out := make([]mbdozing.ImpactRow, 0, limit)
	for rows.Next() {
		var row mbdozing.ImpactRow
		var frozen sql.NullFloat64
		if err := rows.Scan(&row.ProductSysID, &row.ProductCode, &row.ProductName, &row.IsLocked, &frozen); err != nil {
			return nil, mbdozing.Totals{}, fmt.Errorf("mb_dozing_impact_repository: scan: %w", err)
		}
		if frozen.Valid {
			v := frozen.Float64
			row.FrozenDozing = &v
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, mbdozing.Totals{}, fmt.Errorf("mb_dozing_impact_repository: iterate: %w", err)
	}

	return out, totals, nil
}
