-- Removes only rows marked 'heatset_machine_default'. A CAPP row that got a
-- value afterwards is kept so the value is never orphaned.

BEGIN;

DELETE FROM cost_product_applicable_param a
WHERE a.capp_created_by = 'heatset_machine_default'
  AND NOT EXISTS (
      SELECT 1 FROM cost_product_parameter cpp
      WHERE cpp.cpp_product_sys_id = a.capp_product_sys_id
        AND cpp.cpp_param_id = a.capp_param_id);

DELETE FROM mst_machine_param_default
WHERE created_by = 'heatset_machine_default';

COMMIT;
