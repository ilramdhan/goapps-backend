-- [T164] PAY-391 (review #283 1.2): koreksi status pajak mundur (000054) vs approve/close bersamaan.
-- 000054 mengunci periode final FOR SHARE tanpa menulisnya. Approve/close berjalan REPEATABLE READ (InputHash satu
-- snapshot, T023f): bila snapshot approve diambil sebelum koreksi commit, lockPeriod FOR UPDATE hanya menunggu lalu
-- lanjut (baris tidak berubah), hash dihitung dari status pajak lama dan cocok dengan run → APPROVED dengan PTKP lama.
-- Perbaikan: kolom pp_version di pyr_period; fungsi koreksi mengunci periode final FOR UPDATE dan menaikkan pp_version.
-- Approve yang snapshot-nya lebih tua dari koreksi kini gagal 40001 (RUN_IN_PROGRESS "ulangi"); ulangannya melihat
-- status baru → hash beda → CONFLICT (jalankan ulang run). Koreksi yang menunggu approve tetap melihat APPROVED → P0001.
-- Isi fungsi selain kunci + UPDATE versi identik dengan 000054 (000054 tidak diedit).
ALTER TABLE payroll.pyr_period ADD COLUMN IF NOT EXISTS pp_version integer NOT NULL DEFAULT 0;

CREATE OR REPLACE FUNCTION payroll.fn_correct_employee_tax(p_employee_id bigint, p_tax_id varchar, p_valid_from date,
  p_reason varchar) RETURNS integer
LANGUAGE plpgsql SECURITY DEFINER SET search_path = payroll, pg_catalog AS $$
DECLARE
  v_today date := (now() AT TIME ZONE 'Asia/Jakarta')::date;
  v_actor text := NULLIF(btrim(current_setting('app.user_id', true)), '');
  v_co smallint; v_div text; v_resign date; v_version int; v_bad record; v_later boolean;
BEGIN
  IF p_tax_id IS NULL OR btrim(p_tax_id) = '' OR p_valid_from IS NULL OR p_reason IS NULL OR btrim(p_reason) = ''
     OR v_actor IS NULL THEN
    RAISE EXCEPTION 'koreksi status pajak: tax_id, valid_from, alasan, dan app.user_id wajib' USING ERRCODE = '22023';
  END IF;
  IF p_valid_from > v_today OR extract(year FROM p_valid_from)::int < extract(year FROM v_today)::int - 1 THEN
    RAISE EXCEPTION 'koreksi status pajak: valid_from % di luar tahun pajak berjalan/lalu atau di masa depan', p_valid_from
      USING ERRCODE = '22023';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM payroll.pyr_static_value v JOIN payroll.pyr_rule_set r ON r.prs_id = v.psv_rule_set_id
                 WHERE r.prs_status = 'ACTIVE' AND v.psv_vs_code = 'EMPTAX' AND v.psv_code = p_tax_id) THEN
    RAISE EXCEPTION 'koreksi status pajak: % bukan kode EMPTAX rule set aktif', p_tax_id USING ERRCODE = '22023';
  END IF;
  SELECT pe_company_id, pe_division, pe_resign_date INTO v_co, v_div, v_resign
  FROM payroll.pyr_employee WHERE pe_id = p_employee_id FOR UPDATE;
  IF NOT FOUND OR NOT payroll.fn_in_scope(v_co, v_div) THEN
    RAISE EXCEPTION 'koreksi status pajak: karyawan % tidak ditemukan', p_employee_id USING ERRCODE = 'P0002';
  END IF;
  -- Periode final tiap tahun pajak yang terdampak (tahun D s.d. tahun berjalan). Kunci dulu, lalu periksa status.
  FOR v_bad IN
    SELECT pp_yymm, pp_status FROM payroll.pyr_period p
    WHERE pp_company_id = v_co AND pp_division = v_div
      AND pp_yymm / 100 BETWEEN extract(year FROM p_valid_from)::int AND extract(year FROM v_today)::int
      AND (pp_yymm % 100 = 12 OR (v_resign IS NOT NULL AND v_resign BETWEEN pp_date_from AND pp_date_to))
    ORDER BY pp_yymm FOR UPDATE
  LOOP
    IF v_bad.pp_status IN ('APPROVED', 'CLOSED') THEN
      RAISE EXCEPTION 'Periode % % % sudah %, status pajak tidak boleh dikoreksi', v_co, v_bad.pp_yymm, v_div, v_bad.pp_status
        USING ERRCODE = 'P0001';
    END IF;
    -- T164: tulis baris periode supaya approve/close REPEATABLE READ yang snapshot-nya diambil sebelum koreksi ini
    -- commit gagal 40001 di lockPeriod (FOR UPDATE atas baris yang diubah sesudah snapshot), bukan approve dengan PTKP lama.
    UPDATE payroll.pyr_period SET pp_version = pp_version + 1
    WHERE pp_company_id = v_co AND pp_yymm = v_bad.pp_yymm AND pp_division = v_div;
  END LOOP;

  v_later := EXISTS (SELECT 1 FROM payroll.pyr_employee_tax_hist
                     WHERE peth_employee_id = p_employee_id AND peth_valid_from > p_valid_from);
  -- Tanpa perubahan sesudah D, status terkini = X (trigger 000053 menulis baris hari ini bila berubah; konsisten).
  UPDATE payroll.pyr_employee
  SET pe_tax_id = CASE WHEN v_later THEN pe_tax_id ELSE p_tax_id END,
      updated_by = v_actor, updated_at = now(), pe_version = pe_version + 1
  WHERE pe_id = p_employee_id RETURNING pe_version INTO v_version;
  IF NOT v_later THEN -- baris hari ini dari trigger 000053 hanya gema koreksi ini (X sudah berlaku sejak D)
    DELETE FROM payroll.pyr_employee_tax_hist
    WHERE peth_employee_id = p_employee_id AND peth_valid_from > p_valid_from;
  END IF;
  INSERT INTO payroll.pyr_employee_tax_hist (peth_employee_id, peth_valid_from, peth_tax_id, peth_source, peth_reason, created_by)
  VALUES (p_employee_id, p_valid_from, p_tax_id, 'CORRECT', btrim(p_reason), v_actor)
  ON CONFLICT (peth_employee_id, peth_valid_from)
  DO UPDATE SET peth_tax_id = EXCLUDED.peth_tax_id, peth_source = 'CORRECT', peth_reason = EXCLUDED.peth_reason,
                created_by = EXCLUDED.created_by, created_at = now();
  RETURN v_version;
END $$;
