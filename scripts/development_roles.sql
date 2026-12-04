-- One-time setup in a dedicated development database, as its administrator.
-- Never reuse these development-only credentials outside your local machine.
BEGIN;
CREATE ROLE wallet_runtime NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS;
CREATE ROLE wallet_app LOGIN PASSWORD 'wallet_app_dev_only'
 NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS IN ROLE wallet_runtime;
-- PostgreSQL 14 grants CREATE on public to PUBLIC by default.
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
COMMIT;
