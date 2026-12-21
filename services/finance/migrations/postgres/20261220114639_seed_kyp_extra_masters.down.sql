-- Removes the masters of 20261220114639 unless a document already uses them (FK would reject it).
DELETE FROM kyp_process_type pt
WHERE pt.code IN ('CARPET_TWISTER', 'ASSEMBLY_WINDER') AND pt.created_by = 'seed'
  AND NOT EXISTS (SELECT 1 FROM kyp_step s WHERE s.process_type_code = pt.code);

DELETE FROM kyp_material_type mt
WHERE mt.code = 'LOW_MELT_YARN' AND mt.created_by = 'seed'
  AND NOT EXISTS (SELECT 1 FROM kyp_material m WHERE m.material_type_code = mt.code);
