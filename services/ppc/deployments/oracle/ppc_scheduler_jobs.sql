-- =============================================================================
-- PPC: DBMS_SCHEDULER jobs for the MGTDAT summary procedures read by PPC ETL.
-- Run as MGTDAT (has CREATE JOB) on Oracle 11.2 prod. Idempotent: re-running
-- drops and recreates the jobs.
--
-- Jobs are created DISABLED. Enable them with ppc_scheduler_jobs_enable.sql
-- after the manual timed run (step 1) looks acceptable.
--
--   Procedure                     Table refreshed            Window   Schedule
--   PRC_PPC_TXT_PRODUCTION        PPC_TXT_PRODUCTION (TXT+TWT)  7 days  :00 :15 :30 :45
--   PRC_PPC_SPG_PRODUCTION        PPC_SPG_PRODUCTION            2 days  :05 :20 :35 :50
--   PRC_PPC_GRADE_ACTUAL          PPC_GRADE_ACTUAL              1 day   :10 :40
--
-- PPC ETL reads these tables every 15 min (etl.interval_minutes) by LAST_UPDATED,
-- so a 15-min refresh keeps actuals at most ~30 min behind.
-- DBMS_SCHEDULER never starts a job while its previous run is still going, so a
-- slow run delays the next one instead of overlapping it.
-- A job is disabled automatically after 5 consecutive failures (max_failures).
--
-- Rollback: ppc_scheduler_jobs_rollback.sql
-- =============================================================================

SET SERVEROUTPUT ON
SET TIMING ON

-- -----------------------------------------------------------------------------
-- Step 1 (recommended, run once by hand before enabling): time each procedure.
-- Run outside peak hours. Measured on prod 2026-12-18 (SELECT part only): the TXT
-- aggregate returned 4,706 rows in ~30 s; Oracle pushes the 7-day TRN_PRD_DT
-- window into the TXTTRANSFER subquery, so it does not scan all ~37.7M rows.
-- SPG and GRADE not timed yet.
-- Uncomment to run.
-- -----------------------------------------------------------------------------
-- EXEC MGTDAT.PRC_PPC_SPG_PRODUCTION;
-- EXEC MGTDAT.PRC_PPC_GRADE_ACTUAL;
-- EXEC MGTDAT.PRC_PPC_TXT_PRODUCTION;
-- SELECT 'TXT' t, MAX(LAST_UPDATED), COUNT(*) FROM MGTDAT.PPC_TXT_PRODUCTION
-- UNION ALL SELECT 'SPG', MAX(LAST_UPDATED), COUNT(*) FROM MGTDAT.PPC_SPG_PRODUCTION
-- UNION ALL SELECT 'GRD', MAX(LAST_UPDATED), COUNT(*) FROM MGTDAT.PPC_GRADE_ACTUAL;

-- -----------------------------------------------------------------------------
-- Step 2: create the jobs (disabled).
-- -----------------------------------------------------------------------------
DECLARE
    TYPE t_job IS RECORD (name VARCHAR2(30), proc VARCHAR2(61), rule VARCHAR2(200), info VARCHAR2(200));
    TYPE t_jobs IS TABLE OF t_job;
    v_jobs t_jobs := t_jobs();

    PROCEDURE add_job(p_name VARCHAR2, p_proc VARCHAR2, p_rule VARCHAR2, p_info VARCHAR2) IS
    BEGIN
        v_jobs.EXTEND;
        v_jobs(v_jobs.LAST).name := p_name;
        v_jobs(v_jobs.LAST).proc := p_proc;
        v_jobs(v_jobs.LAST).rule := p_rule;
        v_jobs(v_jobs.LAST).info := p_info;
    END;
BEGIN
    add_job('PPC_TXT_PRODUCTION_JOB', 'MGTDAT.PRC_PPC_TXT_PRODUCTION',
            'FREQ=HOURLY;BYMINUTE=0,15,30,45;BYSECOND=0',
            'PPC: refresh PPC_TXT_PRODUCTION (TXT/TWT bobbin actuals, 7-day window)');
    add_job('PPC_SPG_PRODUCTION_JOB', 'MGTDAT.PRC_PPC_SPG_PRODUCTION',
            'FREQ=HOURLY;BYMINUTE=5,20,35,50;BYSECOND=0',
            'PPC: refresh PPC_SPG_PRODUCTION (SPG doff/transfer actuals, 2-day window)');
    add_job('PPC_GRADE_ACTUAL_JOB', 'MGTDAT.PRC_PPC_GRADE_ACTUAL',
            'FREQ=HOURLY;BYMINUTE=10,40;BYSECOND=0',
            'PPC: refresh PPC_GRADE_ACTUAL (packing grade actuals, 1-day window)');

    FOR i IN 1 .. v_jobs.COUNT LOOP
        BEGIN
            DBMS_SCHEDULER.DROP_JOB(job_name => v_jobs(i).name, force => TRUE);
            DBMS_OUTPUT.PUT_LINE('dropped existing ' || v_jobs(i).name);
        EXCEPTION
            WHEN OTHERS THEN
                IF SQLCODE != -27475 THEN  -- ORA-27475: job does not exist
                    RAISE;
                END IF;
        END;

        DBMS_SCHEDULER.CREATE_JOB(
            job_name        => v_jobs(i).name,
            job_type        => 'STORED_PROCEDURE',
            job_action      => v_jobs(i).proc,
            start_date      => SYSTIMESTAMP,
            repeat_interval => v_jobs(i).rule,
            enabled         => FALSE,
            auto_drop       => FALSE,
            comments        => v_jobs(i).info);
        DBMS_SCHEDULER.SET_ATTRIBUTE(v_jobs(i).name, 'max_failures', 5);
        DBMS_SCHEDULER.SET_ATTRIBUTE(v_jobs(i).name, 'logging_level', DBMS_SCHEDULER.LOGGING_RUNS);
        DBMS_OUTPUT.PUT_LINE('created (disabled) ' || v_jobs(i).name || ' -> ' || v_jobs(i).rule);
    END LOOP;
END;
/

-- -----------------------------------------------------------------------------
-- Step 3: check.
-- -----------------------------------------------------------------------------
COLUMN job_name FORMAT A24
COLUMN repeat_interval FORMAT A45
COLUMN state FORMAT A10
SELECT job_name, enabled, state, repeat_interval, max_failures
FROM user_scheduler_jobs
WHERE job_name LIKE 'PPC\_%' ESCAPE '\'
ORDER BY job_name;

-- -----------------------------------------------------------------------------
-- Monitoring (after enabling):
--   SELECT job_name, state, failure_count, last_start_date, last_run_duration, next_run_date
--   FROM user_scheduler_jobs WHERE job_name LIKE 'PPC\_%' ESCAPE '\';
--
--   SELECT job_name, status, actual_start_date, run_duration, error#, additional_info
--   FROM user_scheduler_job_run_details WHERE job_name LIKE 'PPC\_%' ESCAPE '\'
--   ORDER BY actual_start_date DESC;
--
-- Pause / resume one job:
--   EXEC DBMS_SCHEDULER.DISABLE('PPC_TXT_PRODUCTION_JOB');
--   EXEC DBMS_SCHEDULER.ENABLE('PPC_TXT_PRODUCTION_JOB');
-- Run one job now (outside its schedule):
--   EXEC DBMS_SCHEDULER.RUN_JOB('PPC_SPG_PRODUCTION_JOB', use_current_session => FALSE);
-- -----------------------------------------------------------------------------
