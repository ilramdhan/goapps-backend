package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/lib/pq"

	cpp "github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductparameter"
)

// followedLink is a COSTING_LINK / ORION_LINK value that starts with its
// product's Item Code + "-", as stored before a write.
type followedLink struct {
	valueID      int64
	productSysID int64
	paramID      uuid.UUID
	itemCode     string
	text         string
}

// lockFollowedLinksTx locks and returns the links that must follow an Item Code
// change. Call it before the write, and followItemCodeTx after it, in the same
// tx.
func lockFollowedLinksTx(ctx context.Context, tx *sql.Tx, productSysIDs []int64) (links []followedLink, err error) {
	rows, err := tx.QueryContext(ctx, `
SELECT l.cpp_value_id, l.cpp_product_sys_id, l.cpp_param_id, BTRIM(i.cpp_value_text), l.cpp_value_text
FROM cost_product_parameter i
JOIN mst_parameter mi ON mi.id = i.cpp_param_id AND mi.param_code = 'ORION_ITEM' AND mi.deleted_at IS NULL
JOIN cost_product_parameter l ON l.cpp_product_sys_id = i.cpp_product_sys_id
JOIN mst_parameter ml ON ml.id = l.cpp_param_id AND ml.param_code IN ('COSTING_LINK', 'ORION_LINK') AND ml.deleted_at IS NULL
WHERE i.cpp_product_sys_id = ANY(CAST($1 AS bigint[]))
  AND BTRIM(i.cpp_value_text) <> ''
  AND LEFT(l.cpp_value_text, LENGTH(BTRIM(i.cpp_value_text)) + 1) = BTRIM(i.cpp_value_text) || '-'
ORDER BY l.cpp_product_sys_id, l.cpp_param_id
FOR UPDATE OF i, l`, pq.Array(productSysIDs))
	if err != nil {
		return nil, fmt.Errorf("lock item code links: %w", err)
	}
	defer func() {
		if cerr := rows.Close(); cerr != nil && err == nil {
			err = cerr
		}
	}()
	for rows.Next() {
		var l followedLink
		if err := rows.Scan(&l.valueID, &l.productSysID, &l.paramID, &l.itemCode, &l.text); err != nil {
			return nil, fmt.Errorf("scan item code link: %w", err)
		}
		links = append(links, l)
	}
	return links, rows.Err()
}

// followItemCodeTx swaps the old Item Code prefix for the current one in links
// the write left untouched, and records before/after in cost_audit_log. An
// unchanged, blank or removed Item Code changes nothing.
func followItemCodeTx(ctx context.Context, tx *sql.Tx, links []followedLink, actor string) error {
	if len(links) == 0 {
		return nil
	}
	ids := make([]int64, len(links))
	items := make([]string, len(links))
	texts := make([]string, len(links))
	for i, l := range links {
		ids[i], items[i], texts[i] = l.valueID, l.itemCode, l.text
	}
	if _, err := tx.ExecContext(ctx, `
WITH s AS (
    SELECT * FROM unnest(CAST($1 AS bigint[]), CAST($2 AS text[]), CAST($3 AS text[])) AS t(value_id, old_item, old_text)
), upd AS (
    UPDATE cost_product_parameter l
    SET cpp_value_text = BTRIM(i.cpp_value_text) || SUBSTR(s.old_text, LENGTH(s.old_item) + 1),
        cpp_updated_at = NOW(),
        cpp_updated_by = CAST($4 AS text)
    FROM s, cost_product_parameter i, mst_parameter mi, mst_parameter ml
    WHERE l.cpp_value_id = s.value_id
      AND l.cpp_value_text = s.old_text
      AND i.cpp_product_sys_id = l.cpp_product_sys_id
      AND mi.id = i.cpp_param_id AND mi.param_code = 'ORION_ITEM' AND mi.deleted_at IS NULL
      AND BTRIM(i.cpp_value_text) NOT IN ('', s.old_item)
      AND ml.id = l.cpp_param_id
    RETURNING l.cpp_product_sys_id AS pid, ml.param_code AS code, s.old_text, l.cpp_value_text AS new_text
)
INSERT INTO cost_audit_log (cal_entity_type, cal_entity_id, cal_operation, cal_before_data, cal_after_data, cal_user_id)
SELECT 'cost_product_master', pid, 'UPDATE',
       jsonb_object_agg(code, old_text), jsonb_object_agg(code, new_text), LEFT(CAST($4 AS text), 64)
FROM upd GROUP BY pid`,
		pq.Array(ids), pq.Array(items), pq.Array(texts), actor); err != nil {
		return fmt.Errorf("follow item code in links: %w", err)
	}
	return nil
}

// upsertItemCode writes the Item Code and its links in one transaction.
func (r *CostProductParameterRepository) upsertItemCode(ctx context.Context, v *cpp.Value) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer rollbackOnErr(tx)

	locked, err := lockFollowedLinksTx(ctx, tx, []int64{v.ProductSysID})
	if err != nil {
		return err
	}
	links := make([]followedLink, 0, len(locked))
	for _, l := range locked {
		if !v.LinkEdits.Edited(l.productSysID, l.paramID) {
			links = append(links, l)
		}
	}
	if err := upsertValueRow(ctx, tx, v); err != nil {
		return err
	}
	if err := followItemCodeTx(ctx, tx, links, v.FilledBy); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	for _, l := range links {
		v.LinkEdits.MarkReplaced(l.productSysID, l.paramID, l.text)
	}
	return nil
}

// upsertLink writes a link that belongs to a multi-value operation.
func (r *CostProductParameterRepository) upsertLink(ctx context.Context, v *cpp.Value) error {
	if v.LinkEdits.IsStaleResend(v.ProductSysID, v.ParamID, v.ValueText) {
		return nil
	}
	stored, err := r.GetCurrentValueAsText(ctx, v.ProductSysID, v.ParamID)
	if err != nil {
		return err
	}
	if err := upsertValueRow(ctx, r.db, v); err != nil {
		return err
	}
	if v.ValueText == nil || strings.TrimSpace(*v.ValueText) != strings.TrimSpace(stored) {
		v.LinkEdits.MarkEdited(v.ProductSysID, v.ParamID)
	}
	return nil
}

// applicableParamCode returns the param's code, or ErrParamNotApplicable when it
// is not in the product's applicable list.
func (r *CostProductParameterRepository) applicableParamCode(ctx context.Context, productSysID int64, paramID uuid.UUID) (string, error) {
	const q = `
SELECT p.param_code FROM cost_product_applicable_param
JOIN mst_parameter p ON p.id = capp_param_id
WHERE capp_product_sys_id = $1 AND capp_param_id = $2`
	var code string
	err := r.db.QueryRowContext(ctx, q, productSysID, paramID).Scan(&code)
	if errors.Is(err, sql.ErrNoRows) {
		return "", cpp.ErrParamNotApplicable
	}
	if err != nil {
		return "", fmt.Errorf("check applicable: %w", err)
	}
	return code, nil
}
