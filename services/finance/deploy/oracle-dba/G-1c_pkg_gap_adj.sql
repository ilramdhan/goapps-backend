-- ============================================================================
-- G-1c: package MGTDAT.PKG_GAP_ADJ (the only write path from GoApps into OT_ADJ_*)
-- Purpose        : create the package spec + body (NEW object). Port of the lead's
--                  PKG_GOAPPS_ADJ (M-ERP-1c, never run on MGTDAT) onto the GAP_ tables,
--                  same public signatures and error codes (D5), with these fixes:
--                  - GAP_ADJ_LOG gets GAL_ADJH_SYS_ID (NOT NULL) and OLD_ITEM_DESC;
--                  - ADJI_VAL = ROUND(ADJI_QTY_BU/1000 * GSC_STD_COST, 5) (D6, was 7);
--                  - OM_ITEM via LEFT JOIN: a missing item keeps ADJI_ITEM_DESC instead
--                    of NULLing every column;
--                  - APPROVE_ADJ requires batch VALUATED/APPROVED (-20905) and logs the
--                    old head approval fields into GAP_ADJ_HEAD_LOG before the UPDATE;
--                  - period bounds computed into PL/SQL locals: the old code called the
--                    private period_start/period_end inside SQL (PLS-00231 on 11.2);
--                  - RESTORE_ADJ also restores ADJI_ITEM_DESC and the head approval
--                    (unposted heads whose items all still carry this batch) from
--                    GAP_ADJ_HEAD_LOG; RESTORE requires batch VALUATED/APPROVED (-20905);
--                  - APPROVE_ADJ approves only heads that have at least one item;
--                  - NVL(ADJH_APPR_STATUS,0) <> 3 (a NULL status is no longer skipped);
--                  - flex numbers formatted with a wide mask and fixed '.' decimal
--                    separator (no '####' overflow, no NLS dependence).
-- Target schema  : MGTDAT (Oracle 11.2.0.4)
-- Executed by    : DBA / lead connected as MGTDAT (GoApps never runs this script)
-- Prerequisite   : G-1a applied (GAP_ tables, SEQ_GAP_ADJ_LOG)
-- Rollback twin  : G-1c_pkg_gap_adj_rollback.sql (DROP PACKAGE PKG_GAP_ADJ only)
-- Re-runnable    : CREATE OR REPLACE. No COMMIT: GoApps commits after a successful call.
-- sqlplus-only   : the WHENEVER line below (commented in the DataGrip copy).
--
-- ORA codes raised by this package (and the G-1a guard triggers):
--   -20901  period already has posted ADJ heads; integration refused
--   -20902  rate > 20 for prefixes guarded by ODBTRG_COST_VAL_MGT
--   -20903  batch incomplete/inconsistent (row count or control sums differ)
--   -20904  LOCK_BATCH: period has no posted ADJ yet
--   -20905  batch status wrong (not PUSHED in VALUATE; not VALUATED/APPROVED in
--           APPROVE or LOCK)
--   -20906  APPROVE: P_APPR_UID empty or longer than OT_ADJ_HEAD.ADJH_APPR_UID (12)
--   -20910  guard trigger: GAP_STD_BATCH/GAP_STD_COST changed by a user other than MGTDAT
--   -20911  guard trigger: GAP_STD_COST is insert-only; correction = new batch
--   -20912  guard trigger: GAP_STD_COST row inserted into a batch not PUSHED
-- ============================================================================
WHENEVER SQLERROR EXIT FAILURE ROLLBACK

CREATE OR REPLACE PACKAGE MGTDAT.PKG_GAP_ADJ AUTHID DEFINER AS
  -- GoApps: INSERT batch (status PUSHED) + std rows, then call this
  PROCEDURE VALUATE_ADJ (P_BATCH_ID IN NUMBER, P_SUMMARY OUT VARCHAR2);
  -- optional: approve heads whose items were all valuated by this batch, rate > 0
  PROCEDURE APPROVE_ADJ (P_BATCH_ID IN NUMBER, P_APPR_UID IN VARCHAR2, P_SUMMARY OUT VARCHAR2);
  -- rollback before posting: restore ADJ values from the batch logs
  PROCEDURE RESTORE_ADJ (P_BATCH_ID IN NUMBER, P_SUMMARY OUT VARCHAR2);
  -- after posting: mark the batch LOCKED
  PROCEDURE LOCK_BATCH  (P_BATCH_ID IN NUMBER, P_SUMMARY OUT VARCHAR2);
END PKG_GAP_ADJ;
/

CREATE OR REPLACE PACKAGE BODY MGTDAT.PKG_GAP_ADJ AS

  FUNCTION period_start(p VARCHAR2) RETURN DATE IS BEGIN RETURN TO_DATE(p||'01','YYYYMMDD'); END;
  FUNCTION period_end  (p VARCHAR2) RETURN DATE IS BEGIN RETURN LAST_DAY(TO_DATE(p||'01','YYYYMMDD')); END;

  FUNCTION batch_period(P_BATCH_ID NUMBER) RETURN VARCHAR2 IS
    v VARCHAR2(6);
  BEGIN
    SELECT GSB_PERIOD INTO v FROM GAP_STD_BATCH WHERE GSB_BATCH_ID = P_BATCH_ID;
    RETURN v;
  END;

  FUNCTION posted_heads(p VARCHAR2) RETURN NUMBER IS
    d1 DATE := period_start(p); d2 DATE := period_end(p);
    n NUMBER;
  BEGIN
    SELECT COUNT(*) INTO n FROM OT_ADJ_HEAD
     WHERE ADJH_TXN_CODE IN ('INVADJ','MBINVADJ','MBINVADJRP')
       AND TRUNC(ADJH_DT) BETWEEN d1 AND d2
       AND ADJH_POST_STATUS IS NOT NULL;
    RETURN n;
  END;

  PROCEDURE assert_not_posted(p VARCHAR2) IS
    n NUMBER := posted_heads(p);
  BEGIN
    IF n > 0 THEN
      RAISE_APPLICATION_ERROR(-20901, 'Periode '||p||' sudah ada ADJ posted ('||n||' head). Integrasi ditolak.');
    END IF;
  END;

  -- control totals: the Oracle copy must equal what GoApps declared
  PROCEDURE assert_batch_complete(P_BATCH_ID NUMBER) IS
    b GAP_STD_BATCH%ROWTYPE;
    n NUMBER; s_std NUMBER; s_conv NUMBER; s_pvl NUMBER;
  BEGIN
    SELECT * INTO b FROM GAP_STD_BATCH WHERE GSB_BATCH_ID = P_BATCH_ID;
    IF b.GSB_STATUS <> 'PUSHED' THEN
      RAISE_APPLICATION_ERROR(-20905, 'Batch '||P_BATCH_ID||' berstatus '||b.GSB_STATUS||', bukan PUSHED.');
    END IF;
    SELECT COUNT(*), NVL(SUM(GSC_STD_COST),0), NVL(SUM(NVL(GSC_CONV_COST,0)),0), NVL(SUM(NVL(GSC_PROD_VAL_LOSS,0)),0)
      INTO n, s_std, s_conv, s_pvl
      FROM GAP_STD_COST WHERE GSC_BATCH_ID = P_BATCH_ID;
    IF n <> b.GSB_ROW_COUNT OR s_std <> b.GSB_SUM_STD OR s_conv <> b.GSB_SUM_CONV OR s_pvl <> b.GSB_SUM_PVL THEN
      RAISE_APPLICATION_ERROR(-20903, 'Batch '||P_BATCH_ID||' tidak lengkap/tidak konsisten: rows '||n||'/'||b.GSB_ROW_COUNT
                                      ||', sum_std '||s_std||'/'||b.GSB_SUM_STD);
    END IF;
  END;

  PROCEDURE VALUATE_ADJ(P_BATCH_ID IN NUMBER, P_SUMMARY OUT VARCHAR2) IS
    p VARCHAR2(6) := batch_period(P_BATCH_ID);
    d1 DATE := period_start(p); d2 DATE := period_end(p);  -- private functions are not callable from SQL (PLS-00231)
    n_upd NUMBER; n_nocov NUMBER; n_bad NUMBER;
  BEGIN
    assert_not_posted(p);
    assert_batch_complete(P_BATCH_ID);

    -- refuse rate > 20 for the prefixes guarded by ODBTRG_COST_VAL_MGT
    SELECT COUNT(*) INTO n_bad FROM GAP_STD_COST
     WHERE GSC_BATCH_ID = P_BATCH_ID AND GSC_STD_COST > 20
       AND SUBSTR(GSC_ITEM_CODE,1,3) IN ('POY','PTY','ACY','ITY','MMK','TTY','HOY');
    IF n_bad > 0 THEN
      RAISE_APPLICATION_ERROR(-20902, n_bad||' rate > 20 di batch '||P_BATCH_ID);
    END IF;

    -- log the before-values of every row that will be changed
    INSERT INTO GAP_ADJ_LOG (GAL_ID, GAL_BATCH_ID, GAL_ADJH_SYS_ID, GAL_ADJI_SYS_ID, OLD_ITEM_DESC, OLD_RATE, OLD_VAL,
           OLD_FLEX_01, OLD_FLEX_02, OLD_FLEX_03, OLD_FLEX_04, OLD_FLEX_05, OLD_FLEX_06, OLD_FLEX_07,
           OLD_FLEX_08, OLD_FLEX_09, OLD_FLEX_10, OLD_FLEX_11, OLD_FLEX_12, OLD_FLEX_13, OLD_FLEX_14)
    SELECT SEQ_GAP_ADJ_LOG.NEXTVAL, P_BATCH_ID, h.ADJH_SYS_ID, i.ADJI_SYS_ID, i.ADJI_ITEM_DESC, i.ADJI_RATE, i.ADJI_VAL,
           i.ADJI_FLEX_01, i.ADJI_FLEX_02, i.ADJI_FLEX_03, i.ADJI_FLEX_04, i.ADJI_FLEX_05, i.ADJI_FLEX_06, i.ADJI_FLEX_07,
           i.ADJI_FLEX_08, i.ADJI_FLEX_09, i.ADJI_FLEX_10, i.ADJI_FLEX_11, i.ADJI_FLEX_12, i.ADJI_FLEX_13, i.ADJI_FLEX_14
      FROM OT_ADJ_HEAD h JOIN OT_ADJ_ITEM i ON i.ADJI_ADJH_SYS_ID = h.ADJH_SYS_ID
     WHERE h.ADJH_TXN_CODE IN ('INVADJ','MBINVADJ','MBINVADJRP')
       AND TRUNC(h.ADJH_DT) BETWEEN d1 AND d2
       AND NVL(h.ADJH_APPR_STATUS,0) <> 3 AND h.ADJH_POST_STATUS IS NULL
       AND EXISTS (SELECT 1 FROM GAP_STD_COST s
                    WHERE s.GSC_BATCH_ID = P_BATCH_ID AND s.GSC_ITEM_CODE = i.ADJI_ITEM_CODE
                      AND s.GSC_GRADE_CODE = i.ADJI_GRADE_CODE_1 AND s.GSC_SHADE_CODE = i.ADJI_GRADE_CODE_2);

    -- only rows that have a std in this batch (= the logged rows); others are NOT reset
    -- (reported as not covered). Flex formatting is inline: private package functions
    -- cannot be called from SQL (PLS-00231).
    UPDATE OT_ADJ_ITEM i
       SET (ADJI_ITEM_DESC, ADJI_RATE, ADJI_VAL,
            ADJI_FLEX_01, ADJI_FLEX_02, ADJI_FLEX_03, ADJI_FLEX_04, ADJI_FLEX_05, ADJI_FLEX_06,
            ADJI_FLEX_07, ADJI_FLEX_08, ADJI_FLEX_09, ADJI_FLEX_10, ADJI_FLEX_11, ADJI_FLEX_12,
            ADJI_FLEX_13, ADJI_FLEX_14) =
           (SELECT NVL(it.ITEM_NAME, i.ADJI_ITEM_DESC),
                   s.GSC_STD_COST,
                   ROUND(i.ADJI_QTY_BU/1000 * s.GSC_STD_COST, 5),
                   TO_CHAR(ROUND(NVL(s.GSC_CONV_COST,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   TO_CHAR(ROUND(NVL(s.GSC_CHP_CON_KG,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   TO_CHAR(ROUND(NVL(s.GSC_CHP_COST,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   s.GSC_CHP_ITEM_CODE, s.GSC_FG_TYPE, s.GSC_BASIS,
                   TO_CHAR(ROUND(NVL(s.GSC_SELLING_PRICE,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   TO_CHAR(ROUND(NVL(s.GSC_AX_COST,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   TO_CHAR(ROUND(NVL(s.GSC_AX_CONV_COST,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   TO_CHAR(ROUND(NVL(s.GSC_VALUE_LOSS,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   TO_CHAR(ROUND(NVL(s.GSC_PROD_VAL_LOSS,0),5),'FM999999999999990D00000','NLS_NUMERIC_CHARACTERS=''.,'''),
                   s.GSC_MS_BATCH_ITEM,
                   TO_CHAR(P_BATCH_ID), s.GSC_SOURCE
              FROM GAP_STD_COST s
              LEFT JOIN OM_ITEM it ON it.ITEM_CODE = s.GSC_ITEM_CODE
             WHERE s.GSC_BATCH_ID = P_BATCH_ID AND s.GSC_ITEM_CODE = i.ADJI_ITEM_CODE
               AND s.GSC_GRADE_CODE = i.ADJI_GRADE_CODE_1 AND s.GSC_SHADE_CODE = i.ADJI_GRADE_CODE_2)
     WHERE i.ADJI_SYS_ID IN (SELECT l.GAL_ADJI_SYS_ID FROM GAP_ADJ_LOG l WHERE l.GAL_BATCH_ID = P_BATCH_ID);
    n_upd := SQL%ROWCOUNT;

    SELECT COUNT(*) INTO n_nocov
      FROM OT_ADJ_HEAD h JOIN OT_ADJ_ITEM i ON i.ADJI_ADJH_SYS_ID = h.ADJH_SYS_ID
     WHERE h.ADJH_TXN_CODE IN ('INVADJ','MBINVADJ','MBINVADJRP')
       AND TRUNC(h.ADJH_DT) BETWEEN d1 AND d2
       AND NVL(h.ADJH_APPR_STATUS,0) <> 3 AND h.ADJH_POST_STATUS IS NULL
       AND NVL(i.ADJI_FLEX_13,'-') <> TO_CHAR(P_BATCH_ID);

    -- one final batch per period (D7)
    UPDATE GAP_STD_BATCH SET GSB_STATUS = 'SUPERSEDED'
     WHERE GSB_PERIOD = p AND GSB_BATCH_ID <> P_BATCH_ID AND GSB_STATUS NOT IN ('SUPERSEDED','FAILED');
    P_SUMMARY := '{"adj_items_updated":'||n_upd||',"adj_items_not_covered":'||n_nocov||'}';
    UPDATE GAP_STD_BATCH
       SET GSB_STATUS = 'VALUATED', GSB_VALUATED_DT = SYSDATE, GSB_SUMMARY = P_SUMMARY
     WHERE GSB_BATCH_ID = P_BATCH_ID;
  END VALUATE_ADJ;

  PROCEDURE APPROVE_ADJ(P_BATCH_ID IN NUMBER, P_APPR_UID IN VARCHAR2, P_SUMMARY OUT VARCHAR2) IS
    p VARCHAR2(6) := batch_period(P_BATCH_ID);
    d1 DATE := period_start(p); d2 DATE := period_end(p);  -- private functions are not callable from SQL (PLS-00231)
    v_status GAP_STD_BATCH.GSB_STATUS%TYPE;
    n NUMBER;
  BEGIN
    assert_not_posted(p);
    IF P_APPR_UID IS NULL OR LENGTHB(P_APPR_UID) > 12 THEN  -- OT_ADJ_HEAD.ADJH_APPR_UID VARCHAR2(12)
      RAISE_APPLICATION_ERROR(-20906, 'P_APPR_UID wajib 1..12 byte.');
    END IF;
    SELECT GSB_STATUS INTO v_status FROM GAP_STD_BATCH WHERE GSB_BATCH_ID = P_BATCH_ID;
    IF v_status NOT IN ('VALUATED','APPROVED') THEN
      RAISE_APPLICATION_ERROR(-20905, 'Batch '||P_BATCH_ID||' berstatus '||v_status||', bukan VALUATED/APPROVED.');
    END IF;

    -- log the head approval before-values (RESTORE_ADJ source); one row per head per batch
    INSERT INTO GAP_ADJ_HEAD_LOG (GHL_BATCH_ID, GHL_ADJH_SYS_ID, OLD_APPR_STATUS, OLD_APPR_UID, OLD_APPR_DT)
    SELECT P_BATCH_ID, h.ADJH_SYS_ID, h.ADJH_APPR_STATUS, h.ADJH_APPR_UID, h.ADJH_APPR_DT
      FROM OT_ADJ_HEAD h
     WHERE h.ADJH_TXN_CODE IN ('INVADJ','MBINVADJ','MBINVADJRP')
       AND TRUNC(h.ADJH_DT) BETWEEN d1 AND d2
       AND NVL(h.ADJH_APPR_STATUS,0) <> 3 AND h.ADJH_POST_STATUS IS NULL
       AND NOT EXISTS (SELECT 1 FROM OT_ADJ_ITEM i
                        WHERE i.ADJI_ADJH_SYS_ID = h.ADJH_SYS_ID
                          AND (NVL(i.ADJI_RATE,0) <= 0 OR NVL(i.ADJI_FLEX_13,'-') <> TO_CHAR(P_BATCH_ID)))
       AND EXISTS (SELECT 1 FROM OT_ADJ_ITEM i0 WHERE i0.ADJI_ADJH_SYS_ID = h.ADJH_SYS_ID)
       AND NOT EXISTS (SELECT 1 FROM GAP_ADJ_HEAD_LOG g
                        WHERE g.GHL_BATCH_ID = P_BATCH_ID AND g.GHL_ADJH_SYS_ID = h.ADJH_SYS_ID);

    -- approve exactly the logged heads that are still unapproved and unposted
    UPDATE OT_ADJ_HEAD h
       SET ADJH_APPR_STATUS = 3, ADJH_APPR_UID = P_APPR_UID, ADJH_APPR_DT = SYSDATE
     WHERE h.ADJH_SYS_ID IN (SELECT g.GHL_ADJH_SYS_ID FROM GAP_ADJ_HEAD_LOG g WHERE g.GHL_BATCH_ID = P_BATCH_ID)
       AND NVL(h.ADJH_APPR_STATUS,0) <> 3 AND h.ADJH_POST_STATUS IS NULL;
    n := SQL%ROWCOUNT;
    UPDATE GAP_STD_BATCH SET GSB_STATUS = 'APPROVED' WHERE GSB_BATCH_ID = P_BATCH_ID;
    P_SUMMARY := '{"adj_heads_approved":'||n||'}';
  END APPROVE_ADJ;

  PROCEDURE RESTORE_ADJ(P_BATCH_ID IN NUMBER, P_SUMMARY OUT VARCHAR2) IS
    p VARCHAR2(6) := batch_period(P_BATCH_ID);
    v_status GAP_STD_BATCH.GSB_STATUS%TYPE;
    n NUMBER; n_head NUMBER;
  BEGIN
    assert_not_posted(p);
    SELECT GSB_STATUS INTO v_status FROM GAP_STD_BATCH WHERE GSB_BATCH_ID = P_BATCH_ID;
    IF v_status NOT IN ('VALUATED','APPROVED') THEN
      RAISE_APPLICATION_ERROR(-20905, 'Batch '||P_BATCH_ID||' berstatus '||v_status||', bukan VALUATED/APPROVED.');
    END IF;
    UPDATE OT_ADJ_ITEM i
       SET (ADJI_ITEM_DESC, ADJI_RATE, ADJI_VAL,
            ADJI_FLEX_01, ADJI_FLEX_02, ADJI_FLEX_03, ADJI_FLEX_04, ADJI_FLEX_05,
            ADJI_FLEX_06, ADJI_FLEX_07, ADJI_FLEX_08, ADJI_FLEX_09, ADJI_FLEX_10, ADJI_FLEX_11, ADJI_FLEX_12,
            ADJI_FLEX_13, ADJI_FLEX_14) =
           (SELECT l.OLD_ITEM_DESC, l.OLD_RATE, l.OLD_VAL,
                   l.OLD_FLEX_01, l.OLD_FLEX_02, l.OLD_FLEX_03, l.OLD_FLEX_04, l.OLD_FLEX_05,
                   l.OLD_FLEX_06, l.OLD_FLEX_07, l.OLD_FLEX_08, l.OLD_FLEX_09, l.OLD_FLEX_10, l.OLD_FLEX_11, l.OLD_FLEX_12,
                   l.OLD_FLEX_13, l.OLD_FLEX_14
              FROM GAP_ADJ_LOG l
             WHERE l.GAL_BATCH_ID = P_BATCH_ID AND l.GAL_ADJI_SYS_ID = i.ADJI_SYS_ID)
     WHERE i.ADJI_SYS_ID IN (SELECT l2.GAL_ADJI_SYS_ID FROM GAP_ADJ_LOG l2 WHERE l2.GAL_BATCH_ID = P_BATCH_ID)
       AND i.ADJI_FLEX_13 = TO_CHAR(P_BATCH_ID);        -- never overwrite a newer batch's result
    n := SQL%ROWCOUNT;

    -- head approval back to its before-values: only unposted heads still approved whose
    -- items all still carry this batch (a newer batch's valuation is never un-approved)
    UPDATE OT_ADJ_HEAD h
       SET (ADJH_APPR_STATUS, ADJH_APPR_UID, ADJH_APPR_DT) =
           (SELECT g.OLD_APPR_STATUS, g.OLD_APPR_UID, g.OLD_APPR_DT
              FROM GAP_ADJ_HEAD_LOG g
             WHERE g.GHL_BATCH_ID = P_BATCH_ID AND g.GHL_ADJH_SYS_ID = h.ADJH_SYS_ID)
     WHERE h.ADJH_SYS_ID IN (SELECT g2.GHL_ADJH_SYS_ID FROM GAP_ADJ_HEAD_LOG g2 WHERE g2.GHL_BATCH_ID = P_BATCH_ID)
       AND h.ADJH_POST_STATUS IS NULL AND h.ADJH_APPR_STATUS = 3
       AND NOT EXISTS (SELECT 1 FROM OT_ADJ_ITEM i
                        WHERE i.ADJI_ADJH_SYS_ID = h.ADJH_SYS_ID
                          AND NVL(i.ADJI_FLEX_13,'-') <> TO_CHAR(P_BATCH_ID));
    n_head := SQL%ROWCOUNT;

    -- FAILED: the previous batch does NOT become active again (stays SUPERSEDED);
    -- if needed, push a new batch from GoApps.
    UPDATE GAP_STD_BATCH SET GSB_STATUS = 'FAILED', GSB_ERROR = 'RESTORED' WHERE GSB_BATCH_ID = P_BATCH_ID;
    P_SUMMARY := '{"adj_items_restored":'||n||',"adj_heads_restored":'||n_head||'}';
  END RESTORE_ADJ;

  PROCEDURE LOCK_BATCH(P_BATCH_ID IN NUMBER, P_SUMMARY OUT VARCHAR2) IS
    p VARCHAR2(6) := batch_period(P_BATCH_ID);
    n NUMBER := posted_heads(p);
  BEGIN
    IF n = 0 THEN
      RAISE_APPLICATION_ERROR(-20904, 'Periode '||p||' belum ada ADJ posted; lock ditolak.');
    END IF;
    UPDATE GAP_STD_BATCH SET GSB_STATUS = 'LOCKED', GSB_LOCKED_DT = SYSDATE
     WHERE GSB_BATCH_ID = P_BATCH_ID AND GSB_STATUS IN ('VALUATED','APPROVED');
    IF SQL%ROWCOUNT = 0 THEN
      RAISE_APPLICATION_ERROR(-20905, 'Batch '||P_BATCH_ID||' bukan VALUATED/APPROVED.');
    END IF;
    P_SUMMARY := '{"locked":1,"posted_heads":'||n||'}';
  END LOCK_BATCH;

END PKG_GAP_ADJ;
/
