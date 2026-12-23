#!/bin/sh
# Run in the Go image. Only local development and disposable test projects
# use this initializer. A production installation supplies its own secrets.
set -eu
umask 077
case "$1" in
  development) database=stone ;;
  verify) database=stone_test ;;
  *) exit 2 ;;
esac
if [ -s /app/database_url ]; then
  for file in /app/digest_key /db/password /db/app_password /db/catalog_password \
              /owner/database_url /owner/digest_key /catalog/database_url /catalog/digest_key; do
    if [ ! -s "$file" ]; then
      echo '开发密钥卷不完整，请检查项目名称和数据卷，或使用新的 DEV_PROJECT。' >&2
      exit 1
    fi
  done
  exit 0
fi
for file in /db/password /db/app_password /db/catalog_password /app/digest_key; do
  test -e "$file" || openssl rand -hex 32 > "$file"
done
cp /app/digest_key /owner/digest_key
# Maintenance containers are independent. Catalog synchronization never
# reads the application's session key or a migration owner's credentials.
openssl rand -hex 32 > /catalog/digest_key
printf 'postgres://stone_catalog:%s@postgres:5432/%s?sslmode=disable\n' "$(cat /db/catalog_password)" "$database" > /catalog/database_url
printf 'postgres://stone_app:%s@postgres:5432/%s?sslmode=disable\n' "$(cat /db/app_password)" "$database" > /app/database_url
printf 'postgres://postgres:%s@postgres:5432/%s?sslmode=disable\n' "$(cat /db/password)" "$database" > /owner/database_url
chown -R 65532:65532 /app /owner /catalog
chown -R 70:70 /db
if [ "$1" = verify ]; then
  cp /owner/database_url /fixture/database_url
  openssl rand -hex 24 > /fixture/admin
  openssl req -x509 -nodes -newkey rsa:2048 -sha256 -days 2 -subj /CN=web \
    -addext subjectAltName=DNS:web -keyout /tls/server.key -out /tls/server.crt 2>/dev/null
  cp /tls/server.crt /fixture/server.crt
fi
