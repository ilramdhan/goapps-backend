-- [T165] Kembali ke keadaan 000063: pyr_rule_set dan pyr_static_value tabel global tanpa RLS.
-- [T178] p_etl_upd kini hanya ada di pyr_static_value; DROP ... IF EXISTS tetap aman untuk kedua tabel.
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['pyr_rule_set', 'pyr_static_value'] LOOP
    EXECUTE format('DROP POLICY IF EXISTS p_app_sel ON payroll.%I', t);
    EXECUTE format('DROP POLICY IF EXISTS p_ro ON payroll.%I', t);
    EXECUTE format('DROP POLICY IF EXISTS p_etl_sel ON payroll.%I', t);
    EXECUTE format('DROP POLICY IF EXISTS p_etl_ins ON payroll.%I', t);
    EXECUTE format('DROP POLICY IF EXISTS p_etl_upd ON payroll.%I', t);
    EXECUTE format('ALTER TABLE payroll.%I DISABLE ROW LEVEL SECURITY', t);
  END LOOP;
END $$;
