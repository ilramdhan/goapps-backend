-- Down: restore formulas (only where still at the text the up wrote), values, edges and param flags from backups.
BEGIN;

UPDATE mst_formula f
   SET expression = b.old_expression, updated_at = b.old_updated_at, updated_by = b.old_updated_by
  FROM bak_20261216_formula b
 WHERE f.formula_code = b.formula_code AND f.deleted_at IS NULL
   AND f.expression = CASE b.formula_code
        WHEN 'F_YARN_CONV_FACTOR' THEN '1'
        WHEN 'F_YARN_RP_DOZING' THEN 'MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : (MB_SP_DOZING > 0 ? MB_SP_DOZING : 0)'
        WHEN 'F_YARN_MB_COST' THEN 'IS_SUPERBA == 1 ? SUPERBA_MB_COST : (((1 + WASTE_PERC) * (MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : MB_SP_DOZING)) * MB_RATE_MKT / 100.0)'
   END;

UPDATE cost_product_parameter c
   SET cpp_value_numeric = b.old_value_numeric, cpp_value_text = b.old_value_text, cpp_value_flag = b.old_value_flag,
       cpp_updated_at = b.old_updated_at, cpp_updated_by = b.old_updated_by
  FROM bak_20261216_cpp b
 WHERE c.cpp_value_id = b.cpp_value_id;

INSERT INTO formula_param (formula_id, param_id, sort_order)
SELECT b.formula_id, b.param_id, b.sort_order
  FROM bak_20261216_edge b
  JOIN mst_formula f ON f.id = b.formula_id
  JOIN mst_parameter p ON p.id = b.param_id
ON CONFLICT DO NOTHING;

UPDATE mst_parameter p
   SET is_active = b.old_is_active, updated_at = b.old_updated_at, updated_by = b.old_updated_by
  FROM bak_20261216_param b
 WHERE p.id = b.param_id;

DROP TABLE IF EXISTS bak_20261216_formula;
DROP TABLE IF EXISTS bak_20261216_edge;
DROP TABLE IF EXISTS bak_20261216_cpp;
DROP TABLE IF EXISTS bak_20261216_param;

COMMIT;
