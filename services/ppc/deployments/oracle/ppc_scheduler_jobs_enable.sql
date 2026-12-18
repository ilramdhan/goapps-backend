-- PPC: enable the jobs created by ppc_scheduler_jobs.sql. Run as MGTDAT.
-- TXT's SELECT took ~30 s on prod (2026-12-18), well under the 15-min interval.
-- Check the step-1 manual run times first. Comment out a line to keep that job disabled.

SET SERVEROUTPUT ON

BEGIN
    DBMS_SCHEDULER.ENABLE('PPC_SPG_PRODUCTION_JOB');
    DBMS_SCHEDULER.ENABLE('PPC_GRADE_ACTUAL_JOB');
    DBMS_SCHEDULER.ENABLE('PPC_TXT_PRODUCTION_JOB');
    DBMS_OUTPUT.PUT_LINE('PPC jobs enabled');
END;
/

COLUMN job_name FORMAT A24
SELECT job_name, enabled, state, next_run_date
FROM user_scheduler_jobs
WHERE job_name LIKE 'PPC\_%' ESCAPE '\'
ORDER BY job_name;
