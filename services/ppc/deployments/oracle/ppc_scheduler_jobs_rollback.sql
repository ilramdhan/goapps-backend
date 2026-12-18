-- PPC: remove the jobs created by ppc_scheduler_jobs.sql. Run as MGTDAT.
-- Drops only the job definitions; the procedures and PPC_* tables are untouched.
-- force => TRUE stops a run that is in progress (its transaction rolls back).

SET SERVEROUTPUT ON

DECLARE
    TYPE t_names IS TABLE OF VARCHAR2(30);
    v_names t_names := t_names('PPC_TXT_PRODUCTION_JOB', 'PPC_SPG_PRODUCTION_JOB', 'PPC_GRADE_ACTUAL_JOB');
BEGIN
    FOR i IN 1 .. v_names.COUNT LOOP
        BEGIN
            DBMS_SCHEDULER.DROP_JOB(job_name => v_names(i), force => TRUE);
            DBMS_OUTPUT.PUT_LINE('dropped ' || v_names(i));
        EXCEPTION
            WHEN OTHERS THEN
                IF SQLCODE = -27475 THEN  -- ORA-27475: job does not exist
                    DBMS_OUTPUT.PUT_LINE('not found ' || v_names(i));
                ELSE
                    RAISE;
                END IF;
        END;
    END LOOP;
END;
/

SELECT COUNT(*) AS remaining_ppc_jobs
FROM user_scheduler_jobs
WHERE job_name LIKE 'PPC\_%' ESCAPE '\';
