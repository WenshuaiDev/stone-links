#!/bin/sh
set -eu
export TEST_DATABASE_URL="$(cat /fixture/database_url)"
export ADMIN_PASSWORD="$(cat /fixture/admin)"
exec "$@"
