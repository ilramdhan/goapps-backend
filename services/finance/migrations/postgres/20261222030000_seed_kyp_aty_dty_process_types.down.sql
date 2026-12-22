-- Removes the process types of 20261222030000 unless a document already uses them (FK would reject it).
DELETE FROM kyp_process_type pt
WHERE pt.code IN ('ATY', 'DTY') AND pt.created_by = 'seed'
  AND NOT EXISTS (SELECT 1 FROM kyp_step s WHERE s.process_type_code = pt.code);
