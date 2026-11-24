-- ERP demand snapshot: shade name (OM_GRADE_CODE_2.GRADE_NAME) read next to the shade code.
ALTER TABLE cst_erp_adj_demand ADD COLUMN IF NOT EXISTS ced_shade_name VARCHAR(240) NULL;

COMMENT ON COLUMN cst_erp_adj_demand.ced_shade_name IS 'Shade name from legacy OM_GRADE_CODE_2.GRADE_NAME (NULL = unknown).';
