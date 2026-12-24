package postgres

// orionItemValueSQL is a scalar subquery: the product's Item Code (param
// ORION_ITEM), trimmed, NULL when missing or blank. productID is a trusted SQL
// column expression, never user input.
func orionItemValueSQL(productID string) string {
	return `(SELECT NULLIF(BTRIM(cpp.cpp_value_text),'')
		   FROM cost_product_parameter cpp
		   JOIN mst_parameter mp ON mp.id = cpp.cpp_param_id
		  WHERE cpp.cpp_product_sys_id = ` + productID + `
		    AND mp.param_code = 'ORION_ITEM' AND mp.deleted_at IS NULL)`
}

// orionItemSearchSQL matches products whose Item Code is ILIKE the bound
// placeholder. Uncorrelated IN, so the planner hashes it once instead of
// probing per row.
func orionItemSearchSQL(productID, placeholder string) string {
	return productID + ` IN (SELECT cpp.cpp_product_sys_id
		   FROM cost_product_parameter cpp
		   JOIN mst_parameter mp ON mp.id = cpp.cpp_param_id
		  WHERE mp.param_code = 'ORION_ITEM' AND mp.deleted_at IS NULL
		    AND cpp.cpp_value_text ILIKE ` + placeholder + `)`
}

// orionItemNameSearchSQL matches products whose Item Code resolves to an ERP
// item name that is ILIKE the bound placeholder.
func orionItemNameSearchSQL(productID, placeholder string) string {
	return productID + ` IN (SELECT cpp.cpp_product_sys_id
		   FROM cost_erp_item cei_p
		   JOIN cost_product_parameter cpp ON BTRIM(cpp.cpp_value_text) = cei_p.cei_item_code
		   JOIN mst_parameter mp ON mp.id = cpp.cpp_param_id
		  WHERE mp.param_code = 'ORION_ITEM' AND mp.deleted_at IS NULL
		    AND cei_p.cei_item_name ILIKE ` + placeholder + `)`
}
