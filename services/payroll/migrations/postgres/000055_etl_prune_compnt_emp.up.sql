-- [T067a] D-86 (2): `sync employees` menghapus attachment yang tidak ada lagi di spool MGT_PAYROLL_COMPNT_EMP.
-- p_etl (000026) FOR ALL USING (true) dipecah supaya DELETE oleh payroll_etl hanya mengenai baris milik ETL
-- (updated_by 'ETL', atau NULL dari insert ETL sebelum T067a); baris dari aplikasi (user id) dan dummy D-64 tidak bisa dihapus ETL.
DROP POLICY IF EXISTS p_etl ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl_sel ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl_ins ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl_upd ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl_del ON payroll.pyr_employee_component;
CREATE POLICY p_etl_sel ON payroll.pyr_employee_component FOR SELECT TO payroll_etl USING (true);
CREATE POLICY p_etl_ins ON payroll.pyr_employee_component FOR INSERT TO payroll_etl WITH CHECK (true);
CREATE POLICY p_etl_upd ON payroll.pyr_employee_component FOR UPDATE TO payroll_etl USING (true) WITH CHECK (true);
CREATE POLICY p_etl_del ON payroll.pyr_employee_component FOR DELETE TO payroll_etl
  USING (coalesce(updated_by, 'ETL') = 'ETL');
