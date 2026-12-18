-- SALINAN untuk CI/tes dari goapps/deploy/payroll/bootstrap.sql (T028h2): tests/** membacanya dari repo ini.
-- Ubah KEDUANYA bersamaan (stack dev workspace memakai berkas di goapps/deploy/payroll/).
-- =============================================================================
-- Payroll — bootstrap cluster-level (D-04). Dijalankan SUPERUSER, sekali.
-- Sumber: spec 04 §0–2 (+ §13 hanya sebagai acuan; pg_hba tidak dipakai di dev).
-- Variabel psql: pw_app, pw_etl, pw_recon, pw_mig (lihat init.sh).
-- Migrasi aplikasi (T003+) berjalan sebagai payroll_migrator, otomatis ber-ROLE
-- payroll_owner (ALTER ROLE ... IN DATABASE ... SET role), jadi golang-migrate
-- tidak perlu SET ROLE manual. Hak objek (tabel/sequence/fungsi) TIDAK ada di migrasi
-- (ADR 0001, D-66 C): jalankan deploy/grants.sql sebagai payroll_migrator sesudah setiap migrate.
-- DB bernama payroll_db (ADR 0001, D-66 C(1)).
-- =============================================================================
\set ON_ERROR_STOP on

-- 0. ROLE
CREATE ROLE payroll_owner NOLOGIN NOINHERIT;
CREATE ROLE payroll_app      LOGIN NOINHERIT PASSWORD :'pw_app' CONNECTION LIMIT 40;
CREATE ROLE payroll_etl      LOGIN NOINHERIT PASSWORD :'pw_etl' CONNECTION LIMIT 5;
-- payroll_ro = grup baca (NOLOGIN, pemegang hak & policy p_ro lintas divisi, T033g2). Login-nya payroll_recon (INHERIT,
-- anggota payroll_ro) untuk cmd/recon, check_ready.sql, dan cek IT; app.scopes bukan batas keamanan bagi role baca.
CREATE ROLE payroll_ro       NOLOGIN NOINHERIT;
CREATE ROLE payroll_recon    LOGIN INHERIT PASSWORD :'pw_recon' CONNECTION LIMIT 5 IN ROLE payroll_ro;
CREATE ROLE payroll_migrator LOGIN NOINHERIT PASSWORD :'pw_mig' CONNECTION LIMIT 2;
GRANT payroll_owner TO payroll_migrator;

ALTER ROLE payroll_app      SET search_path = payroll, pg_catalog;
ALTER ROLE payroll_etl      SET search_path = payroll_stg, pg_catalog;
ALTER ROLE payroll_recon    SET search_path = payroll, pg_catalog;
ALTER ROLE payroll_migrator SET search_path = payroll, pg_catalog;
ALTER ROLE payroll_app      SET statement_timeout = '5min';
ALTER ROLE payroll_recon    SET default_transaction_read_only = on;
ALTER ROLE payroll_app      SET idle_in_transaction_session_timeout = '2min';

-- 1. DATABASE
CREATE DATABASE payroll_db OWNER payroll_owner ENCODING 'UTF8' TEMPLATE template0
       LC_COLLATE 'C' LC_CTYPE 'C';
REVOKE ALL     ON DATABASE payroll_db FROM PUBLIC;
GRANT  CONNECT ON DATABASE payroll_db TO payroll_app, payroll_etl, payroll_recon, payroll_migrator;
GRANT  TEMP    ON DATABASE payroll_db TO payroll_app, payroll_etl;  -- etl: TEMP lalu INSERT..SELECT (COPY ditolak di tabel ber-RLS)

-- Role operasional cluster (backup_ro, monitor; pola goapps-infra 20-db-grants.sql) tetap boleh CONNECT setelah
-- REVOKE FROM PUBLIC di atas. Hanya diberikan bila role-nya ada: cluster dev/testcontainers tidak memilikinya.
-- Pembatasan role payroll ke DB lain sengaja TIDAK dilakukan di sini: REVOKE CONNECT ON postgres/template1 FROM PUBLIC
-- berdampak ke seluruh server (cluster bersama); itu urusan pg_hba (04§13, DevOps), bukan bootstrap (T166).
DO $$
DECLARE r text;
BEGIN
  FOREACH r IN ARRAY ARRAY['backup_ro','monitor'] LOOP
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = r) THEN
      EXECUTE format('GRANT CONNECT ON DATABASE payroll_db TO %I', r);
    END IF;
  END LOOP;
END $$;

ALTER ROLE payroll_migrator IN DATABASE payroll_db SET role = 'payroll_owner';

\connect payroll_db

-- 2. SCHEMA & HARDENING
REVOKE ALL ON SCHEMA public FROM PUBLIC;
DROP SCHEMA IF EXISTS public CASCADE;

CREATE SCHEMA payroll     AUTHORIZATION payroll_owner;
CREATE SCHEMA payroll_stg AUTHORIZATION payroll_owner;
REVOKE ALL ON SCHEMA payroll, payroll_stg FROM PUBLIC;

GRANT USAGE ON SCHEMA payroll     TO payroll_app, payroll_ro, payroll_etl;  -- etl: hak objek dibatasi di grants.sql
GRANT USAGE ON SCHEMA payroll_stg TO payroll_etl, payroll_app, payroll_ro;

-- backup_ro (pg_dump): baca schema payroll & payroll_stg, termasuk objek yang dibuat migrasi nanti. Hanya bila role ada.
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'backup_ro') THEN
    GRANT USAGE ON SCHEMA payroll, payroll_stg TO backup_ro;
    GRANT SELECT ON ALL TABLES    IN SCHEMA payroll, payroll_stg TO backup_ro;
    GRANT SELECT ON ALL SEQUENCES IN SCHEMA payroll, payroll_stg TO backup_ro;
    ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner IN SCHEMA payroll, payroll_stg GRANT SELECT ON TABLES    TO backup_ro;
    ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner IN SCHEMA payroll, payroll_stg GRANT SELECT ON SEQUENCES TO backup_ro;
  END IF;
END $$;

CREATE EXTENSION IF NOT EXISTS pgcrypto WITH SCHEMA payroll;

CREATE OR REPLACE FUNCTION payroll.trg_block_ext() RETURNS event_trigger
LANGUAGE plpgsql SET search_path = pg_catalog AS $$
DECLARE r record;
BEGIN
  FOR r IN SELECT * FROM pg_event_trigger_ddl_commands() LOOP
    IF r.command_tag IN ('CREATE EXTENSION','CREATE FOREIGN DATA WRAPPER','CREATE SERVER') THEN
      IF r.object_identity ~* '(dblink|postgres_fdw|oracle_fdw|file_fdw)' OR r.command_tag <> 'CREATE EXTENSION' THEN
        RAISE EXCEPTION 'payroll DB: % % dilarang (isolasi)', r.command_tag, r.object_identity;
      END IF;
    END IF;
  END LOOP;
END $$;
CREATE EVENT TRIGGER block_cross_db ON ddl_command_end
  WHEN TAG IN ('CREATE EXTENSION','CREATE FOREIGN DATA WRAPPER','CREATE SERVER')
  EXECUTE FUNCTION payroll.trg_block_ext();

ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner REVOKE ALL ON TABLES    FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner REVOKE ALL ON SEQUENCES FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner IN SCHEMA payroll
      GRANT SELECT ON TABLES TO payroll_ro;
ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner IN SCHEMA payroll_stg
      GRANT SELECT ON TABLES TO payroll_app, payroll_ro;
ALTER DEFAULT PRIVILEGES FOR ROLE payroll_owner IN SCHEMA payroll_stg
      GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO payroll_etl;
