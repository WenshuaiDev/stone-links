docker info --format 'cpu={{.NCPU}} memory={{.MemTotal}}'
docker ps --format '{{.Image}} {{.Status}}'
compose exec -T redis redis-cli info stats | grep expired_keys
harness node /checks/performance/identity/performance.mjs "$1"
compose exec -T redis redis-cli info stats | grep expired_keys
# Unique offline fixture only. Never enumerate the application cache.
compose exec -T redis sh -ec 'redis-cli --scan --pattern "admin:verify:identity:v1:*" | while read -r key; do
  test "$(redis-cli pttl "$key")" != -1 || exit 1
done'
echo 'F04 resources and TTL verified'
