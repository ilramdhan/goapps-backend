package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/lib/pq"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/mbsource"
)

// Helpers for cmd/mb-relink-shades (bulk relink tool). Kept next to the store, no new port.

// AllRelinkShades returns the distinct normalized shades of unlocked non-MB products that
// have an MB_SP_CODE spin pointer or own a live FG spin (same eligibility as ListTargetsByShades).
func (s *MBSourceAutoFillStore) AllRelinkShades(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
SELECT DISTINCT UPPER(TRIM(m.cpm_shade_code))
FROM cost_product_master m
JOIN cost_product_type t ON t.cpt_type_id = m.cpm_product_type_id
LEFT JOIN (SELECT cc.* FROM cost_product_parameter cc
            JOIN mst_parameter p ON p.id = cc.cpp_param_id AND p.param_code = $1 AND p.deleted_at IS NULL) c
       ON c.cpp_product_sys_id = m.cpm_product_sys_id
WHERE NOT m.cpm_is_locked AND t.cpt_type_code <> 'MB' AND (c.cpp_value_mb_spin_id IS NOT NULL OR `+ownLiveFGSpin+`)
  AND m.cpm_shade_code IS NOT NULL AND TRIM(m.cpm_shade_code) <> ''
ORDER BY 1`, mbsource.ParamSPCode)
	if err != nil {
		return nil, fmt.Errorf("list relink shades: %w", err)
	}
	defer closeRows(rows)
	var out []string
	for rows.Next() {
		var sh string
		if err := rows.Scan(&sh); err != nil {
			return nil, fmt.Errorf("scan relink shade: %w", err)
		}
		out = append(out, sh)
	}
	return out, rows.Err()
}

// ProductInfo is the product code and the current MB_SP_CODE value of one product.
type ProductInfo struct {
	Code     string
	OrionTxt string
	SpinID   *uuid.UUID
}

// RelinkProductInfo returns code + current MB_SP_CODE text/pointer per product id.
func (s *MBSourceAutoFillStore) RelinkProductInfo(ctx context.Context, ids []int64) (map[int64]ProductInfo, error) {
	out := make(map[int64]ProductInfo, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.db.QueryContext(ctx, `
SELECT m.cpm_product_sys_id, m.cpm_product_code, COALESCE(c.cpp_value_text, ''), c.cpp_value_mb_spin_id
FROM cost_product_master m
LEFT JOIN cost_product_parameter c ON c.cpp_product_sys_id = m.cpm_product_sys_id
  AND c.cpp_param_id = (SELECT id FROM mst_parameter WHERE param_code = $2 AND deleted_at IS NULL LIMIT 1)
WHERE m.cpm_product_sys_id = ANY($1)`, pq.Array(ids), mbsource.ParamSPCode)
	if err != nil {
		return nil, fmt.Errorf("relink product info: %w", err)
	}
	defer closeRows(rows)
	for rows.Next() {
		var (
			id   int64
			p    ProductInfo
			spin sql.NullString
		)
		if err := rows.Scan(&id, &p.Code, &p.OrionTxt, &spin); err != nil {
			return nil, fmt.Errorf("scan relink product info: %w", err)
		}
		p.SpinID = nullableUUIDPtr(spin)
		out[id] = p
	}
	return out, rows.Err()
}

// RevertForceChange restores one cost_product_parameter row to its before image, only while
// the row still holds the after image (text, numeric, pointer). A row the write inserted
// (c.OldExisted false) is deleted. Returns false (no error) when the row drifted or is gone.
func (s *MBSourceAutoFillStore) RevertForceChange(ctx context.Context, c ForceChange, actor string) (bool, error) {
	var done bool
	err := s.db.Transaction(ctx, func(tx *sql.Tx) error {
		var text sql.NullString
		var num sql.NullFloat64
		var spin sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT cpp_value_text, cpp_value_numeric, cpp_value_mb_spin_id
			FROM cost_product_parameter WHERE cpp_value_id = $1 FOR UPDATE`, c.CppValueID).Scan(&text, &num, &spin)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read row: %w", err)
		}
		if !sameStr(nullableStringPtr(text), c.NewText) || !sameNum(nullableFloat64Ptr(num), c.NewNum) ||
			!forceSameSpin(nullableUUIDPtr(spin), c.NewSpinID) {
			return nil
		}
		if !c.OldExisted {
			_, err = tx.ExecContext(ctx, `DELETE FROM cost_product_parameter WHERE cpp_value_id = $1`, c.CppValueID)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE cost_product_parameter SET cpp_value_text = $2, cpp_value_numeric = $3,
				cpp_value_mb_spin_id = $4, cpp_filled_by = $5, cpp_updated_at = NOW(), cpp_updated_by = $6
				WHERE cpp_value_id = $1`, c.CppValueID, c.OldText, c.OldNum, c.OldSpinID, c.OldFilledBy, actor)
		}
		if err != nil {
			return fmt.Errorf("restore row: %w", err)
		}
		done = true
		return nil
	})
	return done, err
}

func sameStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameNum(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
