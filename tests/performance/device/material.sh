# Sourced only inside the disposable performance project after materialLoad.
# Restore into a second database without writing a dump containing document bytes.
test "$STONE_ENV" = verify
test "$STONE_DB" = stone_test
test -s "$EVIDENCE_DIR/v10.ndjson"
material_storage() {
  sql -c "SELECT state,COUNT(*),coalesce(sum(received_bytes),0),COUNT(cleaned_at)
            FROM device_material_uploads GROUP BY state ORDER BY state;
          SELECT kind,COUNT(*),sum(octet_length(data)) FROM device_material_parts GROUP BY kind ORDER BY kind;"
}
material_storage > "$EVIDENCE_DIR/v10-before-cleanup.txt"
compose run --rm --no-deps -T server cleanup
material_storage > "$EVIDENCE_DIR/v10-after-cleanup.txt"
test "$(sql -c "SELECT count(*) FROM device_material_parts p JOIN device_material_uploads u ON u.id=p.upload_id WHERE u.state IN ('FAILED','EXPIRED','CANCELLED')")" -eq 0
test "$(sql -c "SELECT count(*) FROM device_material_uploads WHERE state='EXPIRED' AND cleaned_at IS NOT NULL")" -ge 1

compose exec -T postgres sh -ec '
  set -o pipefail
  createdb -U postgres stone_material_restore
  pg_dump -U postgres --format=custom --compress=0 stone_test |
    pg_restore -U postgres --exit-on-error -d stone_material_restore
'
material_fingerprints() {
  compose exec -T postgres psql -XqAt -U postgres -d "$1" -v ON_ERROR_STOP=1 -c "
    SELECT v.asset_id,v.revision_no,v.id,v.object_id,m.current_revision_id,v.operation_id
      FROM device_material_versions v JOIN device_materials m ON m.id=v.asset_id
      ORDER BY v.asset_id,v.revision_no;
    SELECT o.upload_id,o.kind,o.page,o.parts,o.size_bytes,o.sha256,
       CASE WHEN count(*)=o.parts AND sum(octet_length(p.data))=o.size_bytes AND
        encode(sha256(string_agg(p.data,''::bytea ORDER BY p.part)),'hex')=o.sha256 THEN 'MATCH' ELSE 'MISMATCH' END
      FROM device_material_objects o LEFT JOIN device_material_parts p USING(upload_id,kind,page)
      GROUP BY o.upload_id,o.kind,o.page ORDER BY o.upload_id,o.kind,o.page;
    SELECT request_id,operation_id,target_id,action,result FROM audit_logs
      WHERE action LIKE 'device.material.%' ORDER BY id;"
}
material_fingerprints stone_test > "$EVIDENCE_DIR/v10-primary.txt"
material_fingerprints stone_material_restore > "$EVIDENCE_DIR/v10-restored.txt"
cmp "$EVIDENCE_DIR/v10-primary.txt" "$EVIDENCE_DIR/v10-restored.txt"
test "$(grep -c '|MATCH$' "$EVIDENCE_DIR/v10-primary.txt")" -ge 12
test "$(grep -c '|MISMATCH$' "$EVIDENCE_DIR/v10-primary.txt")" -eq 0
compose exec -T postgres dropdb -U postgres stone_material_restore
echo 'V10 isolated PostgreSQL restore, all original and preview checksums, history, audits and cleanup verified'
