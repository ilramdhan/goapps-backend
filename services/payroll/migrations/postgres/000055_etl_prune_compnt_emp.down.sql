-- [T067a] kebalikan 000055: policy ETL attachment kembali satu FOR ALL (pola 000026). GRANT DELETE dicabut di deploy/grants.sql.
DROP POLICY IF EXISTS p_etl_sel ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl_ins ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl_upd ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl_del ON payroll.pyr_employee_component;
DROP POLICY IF EXISTS p_etl ON payroll.pyr_employee_component;
CREATE POLICY p_etl ON payroll.pyr_employee_component TO payroll_etl USING (true) WITH CHECK (true);
