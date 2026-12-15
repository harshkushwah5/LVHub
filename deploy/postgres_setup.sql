-- Run as PostgreSQL superuser once to create least-privilege roles

CREATE USER lvhub_app WITH PASSWORD '<strong-password>';
GRANT CONNECT ON DATABASE lvhub TO lvhub_app;
GRANT USAGE ON SCHEMA public TO lvhub_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO lvhub_app;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO lvhub_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO lvhub_app;
ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO lvhub_app;

-- Separate migrator user for schema changes (lvhub migrate)
CREATE USER lvhub_migrator WITH PASSWORD '<different-strong-password>';
GRANT CONNECT ON DATABASE lvhub TO lvhub_migrator;
GRANT ALL ON SCHEMA public TO lvhub_migrator;
