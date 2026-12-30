-- Plantilla idempotente de extensiones y roles PostgreSQL para Neon Free (SPEC-17).
-- Ejecutar conectado por la URL DIRECTA (sin "-pooler.") como propietario de la base de datos.
-- Sin contraseñas hardcodeadas: pasarlas mediante variables de psql (-v).
--
-- Ejemplo de uso:
--   psql "$NEON_DIRECT_ADMIN_DSN" -v ON_ERROR_STOP=1 \
--     -v migrator_password="$MIGRATOR_PASSWORD" \
--     -v app_password="$APP_PASSWORD" \
--     -v worker_password="$WORKER_PASSWORD" \
--     -f deploy/neon/roles-template.sql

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
            NOBYPASSRLS;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lexdag_app') THEN
        CREATE ROLE lexdag_app
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOBYPASSRLS;
    END IF;

    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'lexdag_worker') THEN
        CREATE ROLE lexdag_worker
            LOGIN
            NOSUPERUSER
            NOCREATEDB
            NOCREATEROLE
            NOBYPASSRLS;
    END IF;
END
$$;

ALTER ROLE lexdag_migrator PASSWORD :'migrator_password';
ALTER ROLE lexdag_app      PASSWORD :'app_password';
ALTER ROLE lexdag_worker   PASSWORD :'worker_password';

-- En Neon Free, neondb_owner no es SUPERUSER (ALTER ROLE ... NOSUPERUSER/NOBYPASSRLS falla con 42501);
-- validamos defensivamente que los tres roles permanezcan sin privilegios inseguros.
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_roles
        WHERE rolname IN ('lexdag_migrator', 'lexdag_app', 'lexdag_worker')
          AND (rolsuper OR rolbypassrls)
    ) THEN
        RAISE EXCEPTION 'roles lexdag_* no deben tener SUPERUSER ni BYPASSRLS';
    END IF;
END
$$;

GRANT USAGE, CREATE ON SCHEMA public TO lexdag_migrator;
REVOKE CREATE ON SCHEMA public FROM PUBLIC, lexdag_app, lexdag_worker;
GRANT USAGE ON SCHEMA public TO lexdag_app, lexdag_worker;

-- Tras ejecutar esta plantilla, aplicar las migraciones goose usando la URL directa de lexdag_migrator:
--   LEXDAG_MIGRATOR_DSN="postgres://lexdag_migrator:<pass>@<host-directo>/<db>?sslmode=require" just migrate-up
--
-- En producción (Render), LEXDAG_APP_DSN y LEXDAG_WORKER_DSN usan la URL POOLED ("-pooler.")
-- con LEXDAG_DB_SIMPLE_PROTOCOL=true.
