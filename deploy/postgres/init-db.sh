#!/bin/sh
set -eu
export APP_SECRET="$(cat /run/db/app_password)"
export CATALOG_SECRET="$(cat /run/db/catalog_password)"
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname "$POSTGRES_DB" <<'SQL'
\getenv secret APP_SECRET
CREATE ROLE stone_app LOGIN PASSWORD :'secret' NOSUPERUSER NOCREATEDB NOCREATEROLE;
\getenv catalog_secret CATALOG_SECRET
CREATE ROLE stone_catalog LOGIN PASSWORD :'catalog_secret' NOSUPERUSER NOCREATEDB NOCREATEROLE;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
SQL
unset APP_SECRET CATALOG_SECRET
