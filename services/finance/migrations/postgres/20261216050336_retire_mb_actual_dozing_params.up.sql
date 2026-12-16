-- Retire CONV_FACTOR_ACTUAL / RP_DOZING_ACTUAL (000616): MB spin auto-relink makes per-product overrides obsolete.
-- Spec: docs/superpowers/specs/2026-12-16-mb-spin-auto-relink-spec.md Part B (user decision: zero every value > 0).
-- Order: formulas rewritten first, then values zeroed, edges deleted, params deactivated LAST (data kept, pattern 000546).
-- Formulas are rewritten ONLY when ALL THREE match the exact post-000618 text (all-or-nothing; partial match RAISEs).
-- No match: if every formula is already at target or none references the ACTUAL params (fresh DB) the formula step is a
-- no-op; otherwise RAISE (deactivating would leave a formula referencing a retired param).
-- Backups: bak_20261216_formula, bak_20261216_edge, bak_20261216_cpp, bak_20261216_param.
BEGIN;

CREATE TABLE IF NOT EXISTS bak_20261216_formula (
    formula_code   VARCHAR(100) PRIMARY KEY,
    old_expression TEXT NOT NULL,
    old_updated_at TIMESTAMPTZ,
    old_updated_by VARCHAR(100),
    backed_up_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE IF NOT EXISTS bak_20261216_edge (
    formula_id UUID NOT NULL,
    param_id   UUID NOT NULL,
    sort_order INTEGER,
    PRIMARY KEY (formula_id, param_id)
);
CREATE TABLE IF NOT EXISTS bak_20261216_cpp (
    cpp_value_id       BIGINT PRIMARY KEY,
    old_value_numeric  NUMERIC(20,6),
    old_value_text     TEXT,
    old_value_flag     BOOLEAN,
    old_updated_at     TIMESTAMPTZ,
    old_updated_by     VARCHAR(100)
);
CREATE TABLE IF NOT EXISTS bak_20261216_param (
    param_id       UUID PRIMARY KEY,
    old_is_active  BOOLEAN NOT NULL,
    old_updated_at TIMESTAMPTZ,
    old_updated_by VARCHAR(200)
);
COMMENT ON TABLE bak_20261216_formula IS 'Backup written by migration retire_mb_actual_dozing_params; read by its down migration.';
COMMENT ON TABLE bak_20261216_edge IS 'Backup written by migration retire_mb_actual_dozing_params; read by its down migration.';
COMMENT ON TABLE bak_20261216_cpp IS 'Backup written by migration retire_mb_actual_dozing_params; read by its down migration.';
COMMENT ON TABLE bak_20261216_param IS 'Backup written by migration retire_mb_actual_dozing_params; read by its down migration.';

CREATE TEMP TABLE _f_retire (fcode TEXT, old_expr TEXT, new_expr TEXT) ON COMMIT DROP;
INSERT INTO _f_retire VALUES
    ('F_YARN_CONV_FACTOR',
     'CONV_FACTOR_ACTUAL > 0 ? CONV_FACTOR_ACTUAL : 1',
     '1'),
    ('F_YARN_RP_DOZING',
     'RP_DOZING_ACTUAL > 0 ? RP_DOZING_ACTUAL : (MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : (MB_SP_DOZING > 0 ? MB_SP_DOZING : 0))',
     'MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : (MB_SP_DOZING > 0 ? MB_SP_DOZING : 0)'),
    ('F_YARN_MB_COST',
     'IS_SUPERBA == 1 ? SUPERBA_MB_COST : (RP_DOZING_ACTUAL > 0 ? (MB_RATE_MKT * RP_DOZING_ACTUAL / 100.0) : (((1 + WASTE_PERC) * (MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : MB_SP_DOZING)) * MB_RATE_MKT / 100.0))',
     'IS_SUPERBA == 1 ? SUPERBA_MB_COST : (((1 + WASTE_PERC) * (MB_LDR_OVERRIDE > 0 ? MB_LDR_OVERRIDE : MB_SP_DOZING)) * MB_RATE_MKT / 100.0)');

DO $$
DECLARE
    v_old INTEGER;
    v_new INTEGER;
    v_ref INTEGER;
BEGIN
    SELECT COUNT(*) FILTER (WHERE f.expression = t.old_expr), COUNT(*) FILTER (WHERE f.expression = t.new_expr)
      INTO v_old, v_new
      FROM _f_retire t JOIN mst_formula f ON f.formula_code = t.fcode AND f.deleted_at IS NULL;
    IF v_old > 0 AND v_old < 3 THEN
        RAISE EXCEPTION 'retire_mb_actual_dozing_params: partial formula drift (% of 3 expressions match the expected text); aborting', v_old;
    END IF;
    IF v_old = 3 THEN
        INSERT INTO bak_20261216_formula (formula_code, old_expression, old_updated_at, old_updated_by)
        SELECT f.formula_code, f.expression, f.updated_at, f.updated_by
          FROM mst_formula f JOIN _f_retire t ON t.fcode = f.formula_code
         WHERE f.deleted_at IS NULL
        ON CONFLICT (formula_code) DO NOTHING;
        UPDATE mst_formula f
           SET expression = t.new_expr, updated_at = NOW(), updated_by = 'migration_retire_actual'
          FROM _f_retire t
         WHERE f.formula_code = t.fcode AND f.deleted_at IS NULL AND f.expression = t.old_expr;
    ELSE
        SELECT COUNT(*) INTO v_ref FROM mst_formula
         WHERE deleted_at IS NULL AND (expression LIKE '%CONV_FACTOR_ACTUAL%' OR expression LIKE '%RP_DOZING_ACTUAL%');
        IF v_ref > 0 THEN
            RAISE EXCEPTION 'retire_mb_actual_dozing_params: % formula(s) still reference the ACTUAL params but do not match the expected text', v_ref;
        END IF;
        RAISE NOTICE 'retire_mb_actual_dozing_params: formulas already at target / never carried the ACTUAL params; formula step skipped.';
    END IF;
END $$;

-- Values > 0 -> 0 (numeric and flag/text columns are one-of by cpp_one_value_chk; only numeric can be > 0).
INSERT INTO bak_20261216_cpp (cpp_value_id, old_value_numeric, old_value_text, old_value_flag, old_updated_at, old_updated_by)
SELECT c.cpp_value_id, c.cpp_value_numeric, c.cpp_value_text, c.cpp_value_flag, c.cpp_updated_at, c.cpp_updated_by
  FROM cost_product_parameter c JOIN mst_parameter p ON p.id = c.cpp_param_id
 WHERE p.param_code IN ('CONV_FACTOR_ACTUAL', 'RP_DOZING_ACTUAL') AND c.cpp_value_numeric > 0
ON CONFLICT (cpp_value_id) DO NOTHING;

UPDATE cost_product_parameter c
   SET cpp_value_numeric = 0, cpp_updated_at = NOW(), cpp_updated_by = 'migration_retire_actual'
  FROM mst_parameter p
 WHERE p.id = c.cpp_param_id AND p.param_code IN ('CONV_FACTOR_ACTUAL', 'RP_DOZING_ACTUAL') AND c.cpp_value_numeric > 0;

-- Edges formula -> params.
INSERT INTO bak_20261216_edge (formula_id, param_id, sort_order)
SELECT fp.formula_id, fp.param_id, fp.sort_order
  FROM formula_param fp JOIN mst_parameter p ON p.id = fp.param_id
 WHERE p.param_code IN ('CONV_FACTOR_ACTUAL', 'RP_DOZING_ACTUAL')
ON CONFLICT (formula_id, param_id) DO NOTHING;

DELETE FROM formula_param fp
 USING mst_parameter p
 WHERE p.id = fp.param_id AND p.param_code IN ('CONV_FACTOR_ACTUAL', 'RP_DOZING_ACTUAL');

-- Deactivate (data kept).
INSERT INTO bak_20261216_param (param_id, old_is_active, old_updated_at, old_updated_by)
SELECT id, is_active, updated_at, updated_by FROM mst_parameter
 WHERE param_code IN ('CONV_FACTOR_ACTUAL', 'RP_DOZING_ACTUAL')
ON CONFLICT (param_id) DO NOTHING;

UPDATE mst_parameter SET is_active = FALSE, updated_at = NOW(), updated_by = 'migration_retire_actual'
 WHERE param_code IN ('CONV_FACTOR_ACTUAL', 'RP_DOZING_ACTUAL');

COMMIT;
