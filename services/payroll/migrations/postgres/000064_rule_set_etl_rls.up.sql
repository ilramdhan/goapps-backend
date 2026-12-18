-- [T165] Review PR #283 1.3 PAY-018 (D-105): payroll_etl masih memuat rule set legacy (LoadRuleConstants membuat
-- pyr_rule_set id 1, LoadStaticValues meng-upsert pyr_static_value id 1), jadi grant INSERT tetap ada (Opsi B).
-- pyr_rule_set hanya INSERT ... ON CONFLICT DO NOTHING (tanpa UPDATE, D-105 (4), T178): tidak ada p_etl_upd di sana;
-- p_etl_upd hanya di pyr_static_value (upsert).
-- Kedua tabel dulu tanpa RLS (tabel global, I20), sehingga ETL bisa menimpa rule set v2+ (mis. tabel TER/PTKP).
-- Kini RLS: semua role pembaca tetap membaca semua baris, tetapi ETL hanya menulis baris rule set 1
-- (pola pyr_rule_constant 000049). Tanpa DELETE. payroll_app hanya membaca (rule dikelola owner/migrator, 04§11).
-- Owner (payroll_owner, fungsi SECURITY DEFINER seperti fn_correct_employee_tax) tidak terkena RLS (tanpa FORCE).
DO $$
DECLARE t record;
BEGIN
  FOR t IN SELECT * FROM (VALUES
    ('pyr_rule_set',     'prs_id = 1'),
    ('pyr_static_value', 'psv_rule_set_id = 1')
  ) AS v(tbl, cond) LOOP
    EXECUTE format('ALTER TABLE payroll.%I ENABLE ROW LEVEL SECURITY', t.tbl);
    EXECUTE format('DROP POLICY IF EXISTS p_app_sel ON payroll.%I', t.tbl);
    EXECUTE format('DROP POLICY IF EXISTS p_ro ON payroll.%I', t.tbl);
    EXECUTE format('DROP POLICY IF EXISTS p_etl_sel ON payroll.%I', t.tbl);
    EXECUTE format('DROP POLICY IF EXISTS p_etl_ins ON payroll.%I', t.tbl);
    EXECUTE format('DROP POLICY IF EXISTS p_etl_upd ON payroll.%I', t.tbl);
    EXECUTE format('CREATE POLICY p_app_sel ON payroll.%I FOR SELECT TO payroll_app USING (true)', t.tbl);
    EXECUTE format('CREATE POLICY p_ro ON payroll.%I FOR SELECT TO payroll_ro USING (true)', t.tbl);
    EXECUTE format('CREATE POLICY p_etl_sel ON payroll.%I FOR SELECT TO payroll_etl USING (true)', t.tbl);
    EXECUTE format('CREATE POLICY p_etl_ins ON payroll.%I FOR INSERT TO payroll_etl WITH CHECK (%s)', t.tbl, t.cond);
  END LOOP;
  CREATE POLICY p_etl_upd ON payroll.pyr_static_value FOR UPDATE TO payroll_etl
    USING (psv_rule_set_id = 1) WITH CHECK (psv_rule_set_id = 1);
END $$;
