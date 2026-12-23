// Package catalog manages device types and models in the caller's authorization transaction.
package catalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Service struct{ cache *redis.Client }

func New(cache *redis.Client) *Service { return &Service{cache} }

type transaction struct {
	pg.Store
	ctx  context.Context
	tx   *sql.Tx
	plan in.Plan
}

func borrow(ctx context.Context, v in.View, p in.Plan) transaction {
	return transaction{pg.From(ctx, v), ctx, v.Native().(*sql.Tx), p}
}

func (t transaction) row(q string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(t.ctx, q, args...)
}
func (t transaction) rows(q string, args ...any) (*sql.Rows, error) {
	return t.tx.QueryContext(t.ctx, q, args...)
}
func (t transaction) exec(q string, args ...any) error {
	_, err := t.tx.ExecContext(t.ctx, q, args...)
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		switch pe.ConstraintName {
		case "device_type_siblings":
			return conflict("TYPE_NAME_TAKEN", "name")
		case "device_model_code":
			return conflict("MODEL_CODE_TAKEN", "code")
		}
	}
	return err
}
func (t transaction) actor() string     { return t.plan.Subject.ID }
func (t transaction) actorName() string { s, _ := in.BrowserSession(t.ctx); return s.User.DisplayName }
func (t transaction) has(code string) bool {
	return code == t.plan.PermissionCode || slices.Contains(t.plan.AllowedActions, code) || len(t.plan.Related[code].Branches) > 0
}
func (t transaction) devices(start int) (string, []any, error) {
	return scope.Predicate(t.plan.Related[a.DeviceRead], "d", start)
}
func fail(reason string) error   { return &in.Error{Reason: reason} }
func invalid(field string) error { return &in.Error{Reason: "INVALID_ARGUMENT", Field: field} }
func conflict(detail, field string) error {
	return &in.Error{Reason: "STATE_CONFLICT", DetailCode: detail, Field: field}
}
func missing() error                { return fail("TARGET_NOT_FOUND") }
func stale() error                  { return fail("PREVIEW_STALE") }
func versionConflict() error        { return fail("VERSION_CONFLICT") }
func required(s string, n int) bool { _, ok := d.Text(s, true, n); return ok }
func valid(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}
func ptr[T any](v T) *T { return &v }
func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
func digest(parts ...any) string {
	data, err := json.Marshal(parts)
	if err != nil {
		panic(err)
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
func checkMask[T ~int32](mask []T, required []bool, lists ...bool) error {
	if len(mask) == 0 {
		return invalid("changedFields")
	}
	used := make(map[T]bool)
	for _, field := range mask {
		if field < 1 || int(field) > len(required)+len(lists) || used[field] {
			return invalid("changedFields")
		}
		used[field] = true
	}
	for i, present := range required {
		if used[T(i+1)] != present {
			return invalid("changedFields")
		}
	}
	// Unselected repeated fields are always emitted as empty arrays.
	for i, present := range lists {
		if present && !used[T(len(required)+i+1)] {
			return invalid("changedFields")
		}
	}
	return nil
}

type pager interface {
	GetPage() int32
	GetPageSize() int32
}
type page struct{ number, size int32 }

func pagination(r pager) (page, error) {
	p := page{r.GetPage(), r.GetPageSize()}
	if p.number == 0 {
		p.number = 1
	}
	if p.size == 0 {
		p.size = 20
	}
	if p.number < 1 || p.number > 1000000 {
		return p, invalid("page")
	}
	if p.size != 20 && p.size != 50 && p.size != 100 {
		return p, invalid("pageSize")
	}
	return p, nil
}
func (p page) suffix() string { return fmt.Sprintf(" LIMIT %d OFFSET %d", p.size, (p.number-1)*p.size) }

// Bind the preview to the actual grant generations, including global actions
// with no condition groups, not to an unrelated catalogue or session revision.
func sources(p in.Plan) string {
	var ids []string
	for _, b := range p.Branches {
		ids = append(ids, digest(b.GrantID, b.GrantVersion, b.RoleVersion, b.From, b.Until, b.Required))
	}
	slices.Sort(ids)
	return digest(ids)
}

type frozen struct {
	Actor, Session, Action, Access, Proof string
	Input                                 []byte
	Batch                                 *modelBatch
	Expires                               time.Time
}

func (s *Service) save(t transaction, input proto.Message, proof string, batch *modelBatch) (string, *timestamppb.Timestamp, error) {
	raw, err := proto.Marshal(input)
	if err != nil {
		return "", nil, err
	}
	expires := time.Now().UTC().Add(5 * time.Minute)
	if t.plan.NextChangeAt != nil && expires.After(*t.plan.NextChangeAt) {
		expires = *t.plan.NextChangeAt
	}
	if user, ok := in.BrowserSession(t.ctx); ok && !user.AbsoluteExpiresAt.IsZero() && expires.After(user.AbsoluteExpiresAt) {
		expires = user.AbsoluteExpiresAt
	}
	if time.Until(expires) < time.Millisecond {
		return "", nil, stale()
	}
	f := frozen{t.actor(), in.SessionKey(t.ctx), t.plan.PermissionCode, sources(t.plan), proof, raw, batch, expires}
	data, err := json.Marshal(f)
	if err != nil {
		return "", nil, err
	}
	token := uuid.NewString()
	if err = s.cache.Set(t.ctx, "device:catalog:"+token, data, time.Until(expires)).Err(); err != nil {
		return "", nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	return token, timestamppb.New(expires), nil
}
func (s *Service) load(t transaction, token string, input proto.Message) (*frozen, error) {
	if !valid(token) {
		return nil, invalid("previewToken")
	}
	raw, err := s.cache.Get(t.ctx, "device:catalog:"+token).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, stale()
	}
	var f frozen
	if err != nil || json.Unmarshal(raw, &f) != nil {
		return nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	if f.Actor != t.actor() || f.Session != in.SessionKey(t.ctx) || f.Action != t.plan.PermissionCode || f.Access != sources(t.plan) || time.Now().After(f.Expires) {
		return nil, stale()
	}
	if input != nil && proto.Unmarshal(f.Input, input) != nil {
		return nil, stale()
	}
	return &f, nil
}

type operation interface {
	proto.Message
	GetOperationId() string
}
type confirmation interface {
	operation
	GetPreviewToken() string
}

func (t transaction) begin(r operation, token, batch string) (pg.Operation, bool, error) {
	if !valid(r.GetOperationId()) {
		return pg.Operation{}, false, invalid("operationId")
	}
	audit := in.AuditFrom(t.ctx)
	data, err := proto.Marshal(r)
	if err != nil {
		return pg.Operation{}, false, err
	}
	op := pg.Operation{Actor: t.actor(), ID: r.GetOperationId(), Action: t.plan.PermissionCode, Input: digest(data, in.SessionKey(t.ctx)), Batch: batch, Request: audit.RequestID, Client: audit.ClientRequestID}
	if token != "" {
		op.Preview = digest(token)
	}
	*in.Result(t.ctx) = in.ModuleResult{OperationID: op.ID, BatchID: batch, SkipAudit: true}
	previous, err := t.Start(op)
	if err != nil {
		return op, false, err
	}
	if previous != nil {
		return *previous, true, nil
	}
	return op, false, nil
}
func receipt(op pg.Operation) *pb.Receipt {
	r := &pb.Receipt{OperationId: op.ID, Outcome: op.Outcome, RequestId: op.Request, ClientRequestId: opt(op.Client), TargetId: opt(op.Target), BatchId: opt(op.Batch)}
	if op.Version > 0 {
		r.Version = &op.Version
	}
	return r
}
func (t transaction) finish(op pg.Operation, target, kind, fields string, version int64) (*pb.Receipt, error) {
	op.Target, op.Version, op.Outcome = target, version, "SUCCESS"
	if err := t.Finish(op); err != nil {
		return nil, err
	}
	*in.Result(t.ctx) = in.ModuleResult{OperationID: op.ID, Category: "SECURITY", TargetID: target, TargetType: kind, Summary: fields, VersionBefore: version - 1, VersionAfter: version}
	return receipt(op), nil
}

func change(before []*pb.Difference, field, old, next string) []*pb.Difference {
	if old == next {
		return before
	}
	return append(before, &pb.Difference{Field: field, Before: old, After: next})
}
func fields(changes []*pb.Difference, kind string) string {
	names := []string{kind}
	for _, c := range changes {
		names = append(names, c.Field)
	}
	return strings.Join(names, ",")
}
func eventChanges(changes []*pb.Difference) []byte {
	values := make([]d.Change, len(changes))
	for i, c := range changes {
		values[i] = d.Change{Field: c.Field, Before: c.Before, After: c.After}
	}
	data, _ := json.Marshal(values)
	return data
}

type event struct {
	typeID, modelID, action, reason, parentID, childKey, itemID string
	version                                                     int64
	changes                                                     []*pb.Difference
}

func (t transaction) record(op pg.Operation, e event) (string, error) {
	id := uuid.NewString()
	meta := in.AuditFrom(t.ctx)
	err := t.exec(`INSERT INTO device_catalog_events(id,type_id,model_id,event_type,changes,actor_id,actor_name,reason,
    request_id,operation_id,client_request_id,version,parent_id,child_key,batch_id,item_id)
    VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`, id, opt(e.typeID), opt(e.modelID), e.action,
		eventChanges(e.changes), t.actor(), t.actorName(), opt(e.reason), meta.RequestID, op.ID, meta.ClientRequestID, e.version, opt(e.parentID), opt(e.childKey), opt(op.Batch), opt(e.itemID))
	if err != nil {
		return "", err
	}
	switch {
	case e.modelID != "" && e.action != "CREATE" && e.action != "DELETE":
		err = t.exec("INSERT INTO device_catalog_impacts(event_id,model_id) VALUES($1,$2)", id, e.modelID)
	case e.typeID != "" && slices.Contains([]string{"UPDATE", "MOVE", "ENABLE", "DISABLE"}, e.action):
		// Capture the suffix at event time. A later rename or reclassification
		// must not rewrite the historical path shown on the device.
		err = t.exec(`WITH subtree AS MATERIALIZED (
    SELECT t.id,t.path_names[cardinality(t.path_names)-p.depth+1:] AS suffix
    FROM device_type_paths p JOIN device_type_view t ON t.id=p.descendant_id WHERE p.ancestor_id=$2
 ) INSERT INTO device_catalog_impacts(event_id,type_id,model_id,suffix)
    SELECT $1::uuid,id,NULL::uuid,suffix FROM subtree
    UNION ALL SELECT $1::uuid,NULL::uuid,m.id,s.suffix FROM subtree s JOIN device_models m ON m.type_id=s.id
        WHERE m.deleted_at IS NULL`, id, e.typeID)
	}
	return id, err
}
