package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/lib/pq"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

const (
	productGuardSQL = `
		SELECT COALESCE(pt.cpt_type_code, ''), COALESCE(pm.cpm_shade_code, ''), pm.cpm_is_active, pm.cpm_is_locked
		FROM cost_product_master pm
		LEFT JOIN cost_product_type pt ON pt.cpt_type_id = pm.cpm_product_type_id
		WHERE pm.cpm_product_sys_id = $1`
	productGuardForUpdateSQL = productGuardSQL + ` FOR UPDATE OF pm`
)

// copyParamsNeverCodes are values that identify the product itself. The links start with the item code.
var copyParamsNeverCodes = []string{
	"ORION_ITEM", "COSTING_LINK", "ORION_LINK", "ITEM_NAME", "SHADE_CODE", "SHADE_NAME",
}

// copyParamsShadeCodes are values that describe the masterbatch of the source's shade.
var copyParamsShadeCodes = []string{
	"MB_SP_CODE", "MB_SP_DYE", "MB_SP_DENIER", "MB_SP_FILAMENT", "MB_SP_CC", "MB_SP_DOZING", "MB_RATE_MKT",
	"MB_COST_MKT", "RP_DOZING", // calculated from the ones above
}

type productGuard struct {
	typeCode, shade string
	active, locked  bool
}

// loadProductGuard runs productGuardSQL or productGuardForUpdateSQL and refuses MB products.
func loadProductGuard(ctx context.Context, tx *sql.Tx, query string, productSysID int64) (productGuard, error) {
	var g productGuard
	err := tx.QueryRowContext(ctx, query, productSysID).Scan(&g.typeCode, &g.shade, &g.active, &g.locked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return g, fmt.Errorf("product %d: %w", productSysID, costproductmaster.ErrNotFound)
	case err != nil:
		return g, fmt.Errorf("load product %d: %w", productSysID, err)
	case g.typeCode == mbCostProductTypeCode:
		return g, fmt.Errorf("product %d: %w", productSysID, costproductmaster.ErrMBProductNotSupported)
	}
	return g, nil
}

// CopyParams upserts the source's CAPP and CPP rows onto the target.
func (r *CostProductMasterRepository) CopyParams(
	ctx context.Context, in costproductmaster.CopyParamsInput,
) (costproductmaster.CopyParamsOutput, error) {
	var out costproductmaster.CopyParamsOutput
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error {
		target, err := loadProductGuard(ctx, tx, productGuardForUpdateSQL, in.ProductSysID)
		if err != nil {
			return err
		}
		source, err := loadProductGuard(ctx, tx, productGuardSQL, in.SourceProductSysID)
		if err != nil {
			return err
		}
		if !target.active {
			return costproductmaster.ErrInactive
		}
		if target.locked {
			return costproductmaster.ErrLocked
		}
		skip := copyParamsNeverCodes
		if !strings.EqualFold(strings.TrimSpace(source.shade), strings.TrimSpace(target.shade)) {
			skip = append(append([]string{}, skip...), copyParamsShadeCodes...)
		}
		out, err = copyParamsTx(ctx, tx, in, skip)
		return err
	})
	if err != nil {
		return costproductmaster.CopyParamsOutput{}, err
	}
	return out, nil
}

func copyParamsTx(
	ctx context.Context, tx *sql.Tx, in costproductmaster.CopyParamsInput, skip []string,
) (costproductmaster.CopyParamsOutput, error) {
	var out costproductmaster.CopyParamsOutput
	if err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(array_agg(p.param_code ORDER BY p.param_code), '{}')
		FROM cost_product_parameter v
		JOIN mst_parameter p ON p.id = v.cpp_param_id
		WHERE v.cpp_product_sys_id = $1 AND p.param_code = ANY($2)`,
		in.SourceProductSysID, pq.Array(skip)).Scan(pq.Array(&out.SkippedParamCodes)); err != nil {
		return out, fmt.Errorf("list skipped params: %w", err)
	}

	res, err := tx.ExecContext(ctx, `
		INSERT INTO cost_product_applicable_param (
			capp_product_sys_id, capp_param_id, capp_is_required, capp_display_order, capp_created_by
		)
		SELECT $1, capp_param_id, capp_is_required, capp_display_order, $2
		FROM cost_product_applicable_param
		WHERE capp_product_sys_id = $3
		ON CONFLICT (capp_product_sys_id, capp_param_id) DO UPDATE SET
			capp_is_required   = EXCLUDED.capp_is_required,
			capp_display_order = EXCLUDED.capp_display_order,
			capp_updated_at    = NOW(),
			capp_updated_by    = EXCLUDED.capp_created_by`,
		in.ProductSysID, in.ActorUserID, in.SourceProductSysID)
	if err != nil {
		return out, fmt.Errorf("copy applicable params: %w", err)
	}
	if out.ApplicableCount, err = res.RowsAffected(); err != nil {
		return out, fmt.Errorf("count applicable params: %w", err)
	}

	res, err = tx.ExecContext(ctx, `
		INSERT INTO cost_product_parameter (
			cpp_product_sys_id, cpp_param_id, cpp_value_numeric, cpp_value_text, cpp_value_flag,
			cpp_value_mb_spin_id, cpp_filled_by, cpp_created_by
		)
		SELECT $1, v.cpp_param_id, v.cpp_value_numeric, v.cpp_value_text, v.cpp_value_flag,
		       v.cpp_value_mb_spin_id, $2, $2
		FROM cost_product_parameter v
		JOIN mst_parameter p ON p.id = v.cpp_param_id
		WHERE v.cpp_product_sys_id = $3 AND p.param_code <> ALL($4)
		ON CONFLICT (cpp_product_sys_id, cpp_param_id) DO UPDATE SET
			cpp_value_numeric    = EXCLUDED.cpp_value_numeric,
			cpp_value_text       = EXCLUDED.cpp_value_text,
			cpp_value_flag       = EXCLUDED.cpp_value_flag,
			cpp_value_mb_spin_id = EXCLUDED.cpp_value_mb_spin_id,
			cpp_filled_at        = NOW(),
			cpp_filled_by        = EXCLUDED.cpp_filled_by,
			cpp_updated_at       = NOW(),
			cpp_updated_by       = EXCLUDED.cpp_filled_by`,
		in.ProductSysID, in.ActorUserID, in.SourceProductSysID, pq.Array(skip))
	if err != nil {
		return out, fmt.Errorf("copy param values: %w", err)
	}
	if out.ValueCount, err = res.RowsAffected(); err != nil {
		return out, fmt.Errorf("count param values: %w", err)
	}
	return out, nil
}

// productDeleteBlockersSQL lists why a product may not be deleted. It includes references whose
// FK is ON DELETE CASCADE / SET NULL or that have no FK, which Postgres would not stop.
const productDeleteBlockersSQL = `
	SELECT COALESCE(array_agg(b.reason ORDER BY b.ord), '{}')
	FROM (VALUES
		(1, 'it has cost results', EXISTS (SELECT 1 FROM cst_product_cost WHERE cpc_product_sys_id = $1)),
		(2, 'it has cost history', EXISTS (SELECT 1 FROM aud_cost_history WHERE ach_product_sys_id = $1)),
		(3, 'it is part of a calculation job', EXISTS (SELECT 1 FROM cal_job_product WHERE cjp_product_sys_id = $1)),
		(4, 'it is used in the route of another product', EXISTS (
			SELECT 1 FROM cost_route_rm rm
			JOIN cost_route_seq s ON s.crs_seq_id = rm.crm_seq_id
			JOIN cost_route_head h ON h.crh_head_id = s.crs_head_id
			WHERE (rm.crm_rm_product_sys_id = $1 OR rm.crm_parent_product_sys_id = $1) AND h.crh_product_sys_id <> $1
		) OR EXISTS (
			SELECT 1 FROM cost_route_seq s
			JOIN cost_route_head h ON h.crh_head_id = s.crs_head_id
			WHERE s.crs_product_sys_id = $1 AND h.crh_product_sys_id <> $1
		)),
		(5, 'it is used in an RM denier override of another product', EXISTS (
			SELECT 1 FROM cost_product_rm_denier_override
			WHERE cpdo_rm_product_sys_id = $1 AND cpdo_product_sys_id <> $1)),
		(6, 'it is linked to a product request', EXISTS (
			SELECT 1 FROM cost_product_request
			WHERE cpr_existing_product_sys_id = $1 OR cpr_reference_product_sys_id = $1
			   OR cpr_linked_route_head_id IN (SELECT crh_head_id FROM cost_route_head WHERE crh_product_sys_id = $1))),
		(7, 'its route has fill tasks', EXISTS (
			SELECT 1 FROM cost_fill_task
			WHERE cft_route_head_id IN (SELECT crh_head_id FROM cost_route_head WHERE crh_product_sys_id = $1))),
		(8, 'it is linked to an MB recipe', EXISTS (
			SELECT 1 FROM mst_mb_head WHERE mbh_fg_product_id = $1 OR mbh_cost_product_id = $1)),
		(9, 'it is linked to an MB spin', EXISTS (
			SELECT 1 FROM mst_mb_spin WHERE mbs_fg_product_id = $1 OR mbs_cost_product_id = $1)),
		(10, 'it is used in ERP costing', EXISTS (SELECT 1 FROM cst_erp_coverage WHERE cec_product_sys_id = $1)
			OR EXISTS (SELECT 1 FROM cst_erp_std_cost WHERE cesc_product_sys_id = $1))
	) AS b(ord, reason, hit)
	WHERE b.hit`

// Delete permanently removes a product and its own data; see costproductmaster.Repository.
func (r *CostProductMasterRepository) Delete(ctx context.Context, productSysID int64) error {
	err := r.db.Transaction(ctx, func(tx *sql.Tx) error { return deleteProductTx(ctx, tx, productSysID) })
	if state, _, ok := pgErrorInfo(err); ok && state == sqlStateFKViolation {
		return fmt.Errorf("%w: it is still referenced by other data", costproductmaster.ErrInUse)
	}
	return err
}

func deleteProductTx(ctx context.Context, tx *sql.Tx, productSysID int64) error {
	// The row lock also blocks new FK references to the product until this transaction ends.
	g, err := loadProductGuard(ctx, tx, productGuardForUpdateSQL, productSysID)
	if err != nil {
		return err
	}
	if g.locked {
		return costproductmaster.ErrLocked
	}
	// Same for its route heads: a request linked now would silently be set to NULL otherwise.
	if _, err := tx.ExecContext(ctx,
		`SELECT 1 FROM cost_route_head WHERE crh_product_sys_id = $1 FOR UPDATE`, productSysID); err != nil {
		return fmt.Errorf("lock route heads of product %d: %w", productSysID, err)
	}

	var reasons []string
	if err := tx.QueryRowContext(ctx, productDeleteBlockersSQL, productSysID).Scan(pq.Array(&reasons)); err != nil {
		return fmt.Errorf("check references of product %d: %w", productSysID, err)
	}
	if len(reasons) > 0 {
		return fmt.Errorf("%w: %s", costproductmaster.ErrInUse, strings.Join(reasons, "; "))
	}

	// Route seq + rm cascade from the head; CAPP, CPP and own denier overrides from the product.
	for _, q := range []string{
		`DELETE FROM cost_route_head WHERE crh_product_sys_id = $1`,
		`DELETE FROM cost_product_level_assignment WHERE cpla_product_sys_id = $1`,
		`DELETE FROM cost_product_master WHERE cpm_product_sys_id = $1`,
	} {
		if _, err := tx.ExecContext(ctx, q, productSysID); err != nil {
			return fmt.Errorf("delete product %d: %w", productSysID, err)
		}
	}
	return nil
}
