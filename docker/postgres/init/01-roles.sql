-- Inicialización idempotente de extensiones y roles PostgreSQL 17 para desarrollo local y CI.
-- Credenciales exclusivamente de desarrollo local; nunca reutilizar en producción.

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS unaccent;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lexdag_migrator') THEN
        CREATE ROLE lexdag_migrator
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOBYPASSRLS
            PASSWORD 'lexdag_dev_migrator_password';
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lexdag_app') THEN
        CREATE ROLE lexdag_app
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOBYPASSRLS
            PASSWORD 'lexdag_dev_app_password';
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lexdag_worker') THEN
        CREATE ROLE lexdag_worker
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOBYPASSRLS
            PASSWORD 'lexdag_dev_worker_password';
    END IF;
END
$$;

ALTER DATABASE lexdag OWNER TO lexdag_migrator;
ALTER SCHEMA public OWNER TO lexdag_migrator;

REVOKE ALL ON SCHEMA public FROM PUBLIC;
REVOKE CREATE ON SCHEMA public FROM lexdag_app, lexdag_worker;
GRANT USAGE ON SCHEMA public TO lexdag_app, lexdag_worker;
GRANT CONNECT ON DATABASE lexdag TO lexdag_migrator, lexdag_app, lexdag_worker;
