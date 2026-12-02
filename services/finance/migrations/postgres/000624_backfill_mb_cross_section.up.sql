-- 000624 — Backfill empty cross section (mst_mb_spin.mbs_cross_section, mst_mb_head.mbh_cross_section)
-- for topic mb-doz-cross (MB_SP_DOZING needs the cross section to scale LDR).
--
-- P1 precheck (prd = stg): 3506 empty spins, 4370 empty heads; token from FG name resolves 3209 spins
-- (RND/TBL), 0 conflicts between sources. Rule: only rows with NULL/'' cross section; token = whole-word
-- match of an ACTIVE code of mst_mb_cross_section in the FG name (cost_product_master.cpm_product_name),
-- falling back to *_final_product when the FG name has no token. More than one distinct code in the
-- chosen source = ambiguous -> left NULL. Filled values are never overwritten.
-- Idempotent / safe to re-run (a second run finds nothing new). Not reversible (see down).
BEGIN;

-- ---- spins ----
WITH cand AS (
    SELECT s.mbs_id AS id, 1 AS pri, c.mbcs_code AS code
    FROM mst_mb_spin s
    JOIN cost_product_master f ON f.cpm_product_sys_id = s.mbs_fg_product_id
    JOIN mst_mb_cross_section c ON c.mbcs_is_active AND c.deleted_at IS NULL
     AND UPPER(f.cpm_product_name) ~ ('(^|[^A-Z0-9])' || c.mbcs_code || '([^A-Z0-9]|$)')
    WHERE s.deleted_at IS NULL AND COALESCE(s.mbs_cross_section, '') = ''
    UNION ALL
    SELECT s.mbs_id, 2, c.mbcs_code
    FROM mst_mb_spin s
    JOIN mst_mb_cross_section c ON c.mbcs_is_active AND c.deleted_at IS NULL
     AND UPPER(s.mbs_final_product) ~ ('(^|[^A-Z0-9])' || c.mbcs_code || '([^A-Z0-9]|$)')
    WHERE s.deleted_at IS NULL AND COALESCE(s.mbs_cross_section, '') = ''
),
best AS (
    SELECT id, MIN(pri) AS pri FROM cand GROUP BY id
),
pick AS (
    SELECT c.id, MIN(c.code) AS code
    FROM cand c JOIN best b ON b.id = c.id AND b.pri = c.pri
    GROUP BY c.id HAVING COUNT(DISTINCT c.code) = 1
)
UPDATE mst_mb_spin s
   SET mbs_cross_section = p.code, updated_at = NOW(), updated_by = 'migration_000624'
  FROM pick p
 WHERE s.mbs_id = p.id AND COALESCE(s.mbs_cross_section, '') = '';

-- ---- heads ----
WITH cand AS (
    SELECT h.mbh_id AS id, 1 AS pri, c.mbcs_code AS code
    FROM mst_mb_head h
    JOIN cost_product_master f ON f.cpm_product_sys_id = h.mbh_fg_product_id
    JOIN mst_mb_cross_section c ON c.mbcs_is_active AND c.deleted_at IS NULL
     AND UPPER(f.cpm_product_name) ~ ('(^|[^A-Z0-9])' || c.mbcs_code || '([^A-Z0-9]|$)')
    WHERE h.deleted_at IS NULL AND COALESCE(h.mbh_cross_section, '') = ''
    UNION ALL
    SELECT h.mbh_id, 2, c.mbcs_code
    FROM mst_mb_head h
    JOIN mst_mb_cross_section c ON c.mbcs_is_active AND c.deleted_at IS NULL
     AND UPPER(h.mbh_final_product) ~ ('(^|[^A-Z0-9])' || c.mbcs_code || '([^A-Z0-9]|$)')
    WHERE h.deleted_at IS NULL AND COALESCE(h.mbh_cross_section, '') = ''
),
best AS (
    SELECT id, MIN(pri) AS pri FROM cand GROUP BY id
),
pick AS (
    SELECT c.id, MIN(c.code) AS code
    FROM cand c JOIN best b ON b.id = c.id AND b.pri = c.pri
    GROUP BY c.id HAVING COUNT(DISTINCT c.code) = 1
)
UPDATE mst_mb_head h
   SET mbh_cross_section = p.code, updated_at = NOW(), updated_by = 'migration_000624'
  FROM pick p
 WHERE h.mbh_id = p.id AND COALESCE(h.mbh_cross_section, '') = '';

COMMIT;
