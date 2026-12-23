package postgres

import (
	"strings"

	"github.com/lib/pq"

	"github.com/mutugading/goapps-backend/services/finance/internal/domain/costproductmaster"
)

// writeCPMFilter appends the Product Master filter as " AND ..." clauses. It is
// shared by CostProductMasterRepository.List and the lookup sync "filter" scope
// so both always select the same products. t is the cost_product_master table
// name or alias; next binds one argument and returns its placeholder.
func writeCPMFilter(where *strings.Builder, t string, f costproductmaster.Filter, next func(any) string) {
	if f.Search != "" {
		p := next("%" + f.Search + "%")
		where.WriteString(" AND (LOWER(" + t + ".cpm_product_code) LIKE LOWER(" + p + ")")
		where.WriteString(" OR LOWER(" + t + ".cpm_product_name) LIKE LOWER(" + p + ")")
		for _, col := range []string{"cpm_erp_item_code", "cpm_flex_02", "cpm_shade_code", "cpm_shade_name"} {
			where.WriteString(" OR LOWER(COALESCE(" + t + "." + col + ",'')) LIKE LOWER(" + p + ")")
		}
		where.WriteString(` OR EXISTS (SELECT 1 FROM cost_product_parameter cpp JOIN mst_parameter mp ON mp.id = cpp.cpp_param_id
			WHERE cpp.cpp_product_sys_id = ` + t + `.cpm_product_sys_id
			AND mp.param_code = 'ORION_ITEM' AND mp.deleted_at IS NULL
			AND LOWER(cpp.cpp_value_text) LIKE LOWER(` + p + `)))`)
	}
	if ids := cpmEffectiveTypeIDs(f); len(ids) > 0 {
		where.WriteString(" AND " + t + ".cpm_product_type_id = ANY(" + next(pq.Array(ids)) + ")")
	}
	if shades := cpmNonEmpty(append([]string{f.ShadeCode}, f.ShadeCodes...)); len(shades) > 0 {
		where.WriteString(" AND " + t + ".cpm_shade_code = ANY(" + next(pq.Array(shades)) + ")")
	}
	// Only GROUP lines of the product's OWN route: a line of an intermediate
	// inside another product's route does not count. Uncorrelated IN so the
	// planner can hash it.
	if groups := cpmNonEmpty(f.RMGroupCodes); len(groups) > 0 {
		where.WriteString(" AND " + t + `.cpm_product_sys_id IN (SELECT crm.crm_parent_product_sys_id FROM cost_route_rm crm
			JOIN cost_route_seq crs ON crs.crs_seq_id = crm.crm_seq_id
			JOIN cost_route_head crh ON crh.crh_head_id = crs.crs_head_id
			WHERE crm.crm_rm_type = 'GROUP' AND crm.crm_rm_group_code = ANY(` + next(pq.Array(groups)) + `)
			AND crh.crh_product_sys_id = crm.crm_parent_product_sys_id
			AND crh.crh_deleted_at IS NULL AND crs.crs_deleted_at IS NULL)`)
	}
	switch f.ActiveFilter {
	case filterActive:
		where.WriteString(" AND " + t + ".cpm_is_active = TRUE")
	case filterInactive:
		where.WriteString(" AND " + t + ".cpm_is_active = FALSE")
	}
}

// cpmNonEmpty returns the non-empty strings of in.
func cpmNonEmpty(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
