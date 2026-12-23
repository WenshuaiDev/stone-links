// Package material owns protected model documents. Requests always borrow
// the identity transaction. Only the queue worker can process staged bytes.
package material

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Service struct {
	pool      *sql.DB
	cache     *redis.Client
	cancel    context.CancelFunc
	workers   sync.WaitGroup
	reports   sync.Map
	wake      chan struct{}
	ticketKey [32]byte
}

func (s *Service) Start(ctx context.Context, pool *sql.DB, cache *redis.Client) error {
	if err := Cleanup(ctx, pool); err != nil {
		return err
	}
	s.pool, s.cache = pool, cache
	s.wake = make(chan struct{}, 2)
	rand.Read(s.ticketKey[:])
	ctx, s.cancel = context.WithCancel(ctx)
	for range 2 {
		s.workers.Go(func() { s.worker(ctx) })
	}
	return nil
}
func (s *Service) Close() {
	if s.cancel != nil {
		s.cancel()
		s.workers.Wait()
		s.reports.Range(func(id, _ any) bool {
			s.takeReport(id.(string))
			return true
		})
	}
}
func Cleanup(ctx context.Context, pool *sql.DB) error {
	for {
		var n int
		if err := pool.QueryRowContext(ctx, `SELECT device_clean_materials()`).Scan(&n); err != nil {
			return err
		}
		if n < 20 {
			return nil
		}
	}
}

type call struct {
	ctx  context.Context
	view in.View
	p    in.Plan
	db   pg.Store
	tx   *sql.Tx
}

func request(ctx context.Context, v in.View, p in.Plan) call {
	return call{ctx, v, p, pg.From(ctx, v), v.Native().(*sql.Tx)}
}
func (c call) row(q string, args ...any) *sql.Row { return c.tx.QueryRowContext(c.ctx, q, args...) }
func (c call) exec(q string, args ...any) error {
	_, err := c.tx.ExecContext(c.ctx, q, args...)
	return err
}
func invalid(field string) error   { return &in.Error{Reason: "INVALID_ARGUMENT", Field: field} }
func conflict(detail string) error { return &in.Error{Reason: "STATE_CONFLICT", DetailCode: detail} }
func fail(reason string) error     { return &in.Error{Reason: reason} }
func missing() error               { return fail("TARGET_NOT_FOUND") }
func stale() error                 { return fail("PREVIEW_STALE") }
func inaccessible(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return missing()
	}
	return err
}
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
func valid(s string) bool {
	id, err := uuid.Parse(s)
	return err == nil && id != uuid.Nil && id.String() == s
}
func digest(b []byte) string { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }
func category(c pb.MaterialCategory) string {
	return strings.TrimPrefix(c.String(), "MATERIAL_CATEGORY_")
}
func (c call) actorName() string {
	principal, _ := in.BrowserSession(c.ctx)
	return principal.User.DisplayName
}
func (c call) deadline() time.Time {
	limit := time.Now().UTC().Add(5 * time.Minute).Truncate(time.Microsecond)
	if t := c.p.NextChangeAt; t != nil && t.Before(limit) {
		limit = *t
	}
	if principal, ok := in.BrowserSession(c.ctx); ok && !principal.AbsoluteExpiresAt.IsZero() && principal.AbsoluteExpiresAt.Before(limit) {
		limit = principal.AbsoluteExpiresAt
	}
	return limit
}

// Bind one complete source. Regranting an equivalent scope or assembling it
// from unrelated roles cannot continue an upload, confirmation or delivery.
func credentials(p in.Plan, relation string) []string {
	var keys []string
	for _, b := range p.Branches {
		if b.GrantID == "" || len(b.Required) == 0 {
			continue
		}
		fields := []any{p.Subject.ID, p.PermissionCode, b.GrantID, b.GrantVersion, b.RoleVersion, b.From, b.Until, relation}
		for _, r := range b.Required {
			fields = append(fields, r.PermissionCode, r.Generation)
			var groups []string
			for _, g := range r.Groups {
				groups = append(groups, g.ID)
			}
			slices.Sort(groups)
			fields = append(fields, groups)
		}
		raw, _ := json.Marshal(fields)
		keys = append(keys, digest(raw))
	}
	slices.Sort(keys)
	return keys
}

func (c call) checkModel(id string, target *pb.ModelTarget, write bool) error {
	if !valid(id) {
		return invalid("modelId")
	}
	if write {
		if err := c.exec(`SELECT pg_advisory_xact_lock_shared(hashtextextended('catalog',71204))`); err != nil {
			return err
		}
		var key string
		if err := c.row(`SELECT id FROM device_models WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, id).Scan(&key); err != nil {
			return inaccessible(err)
		}
	}
	var version int64
	var stamp string
	if err := c.row(`SELECT version,catalog_stamp FROM device_model_view WHERE id=$1`, id).Scan(&version, &stamp); err != nil {
		return inaccessible(err)
	}
	if target != nil && (target.ModelId != id || target.ExpectedVersion != version || target.CatalogStamp != stamp) {
		return fail("VERSION_CONFLICT")
	}
	return nil
}

type writeRequest interface {
	proto.Message
	GetOperationId() string
}
type operation struct {
	pg.Operation
	replay bool
}

func (c call) start(req writeRequest, token string) (operation, error) {
	if !valid(req.GetOperationId()) {
		return operation{}, invalid("operationId")
	}
	if in.SessionKey(c.ctx) == "" {
		return operation{}, fail("SESSION_INVALID")
	}
	m := in.AuditFrom(c.ctx)
	b, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return operation{}, err
	}
	op := pg.Operation{Actor: c.p.Subject.ID, ID: req.GetOperationId(), Action: c.p.PermissionCode, Request: m.RequestID, Client: m.ClientRequestID,
		Input: digest(append([]byte(string(req.ProtoReflect().Descriptor().FullName())+":"+in.SessionKey(c.ctx)+":"), b...))}
	if token != "" {
		op.Preview = digest([]byte(token))
	}
	*in.Result(c.ctx) = in.ModuleResult{OperationID: op.ID, SkipAudit: true}
	old, err := c.db.Start(op)
	if old != nil {
		return operation{*old, true}, nil
	}
	return operation{op, false}, err
}
func receipt(op pg.Operation) *pb.Receipt {
	return &pb.Receipt{OperationId: op.ID, Outcome: op.Outcome, RequestId: op.Request, ClientRequestId: optional(op.Client), TargetId: optional(op.Target), Version: &op.Version}
}
func (c call) finish(op operation, id string, version int64, kind, summary string) (*pb.Receipt, error) {
	if op.replay {
		return receipt(op.Operation), nil
	}
	op.Target, op.Version, op.Outcome = id, version, "SUCCESS"
	if err := c.db.Finish(op.Operation); err != nil {
		return nil, err
	}
	*in.Result(c.ctx) = in.ModuleResult{OperationID: op.ID, TargetID: id, TargetType: kind, Summary: summary, Category: "SECURITY", VersionBefore: version - 1, VersionAfter: version}
	return receipt(op.Operation), nil
}
func (s *Service) GetMaterialOperation(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.GetMaterialOperationRequest)
	if !valid(req.OperationId) {
		return nil, invalid("operationId")
	}
	op, err := pg.From(ctx, v).Find(p.Subject.ID, req.OperationId)
	if err != nil {
		return nil, err
	}
	if op == nil || (op.Action != a.MaterialManage && op.Action != a.MaterialDelete) || !slices.Contains(p.AllowedActions, op.Action) {
		return nil, missing()
	}
	return &pb.GetMaterialOperationResponse{Receipt: receipt(*op)}, nil
}
