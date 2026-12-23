// Package application coordinates device operations within the transaction
// supplied by the authorization service.
package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Service struct{ cache *redis.Client }

func New(cache *redis.Client) *Service { return &Service{cache: cache} }

func valid(id string) bool {
	v, err := uuid.Parse(id)
	return err == nil && v != uuid.Nil && v.String() == id
}
func invalid(field string) error { return &in.Error{Reason: "INVALID_ARGUMENT", Field: field} }
func fail(reason string) error   { return &in.Error{Reason: reason} }
func conflict(detail, field string) error {
	return &in.Error{Reason: "STATE_CONFLICT", Field: field, DetailCode: detail}
}
func missing() error { return fail("TARGET_NOT_FOUND") }
func stale() error   { return fail("PREVIEW_STALE") }
func actorName(ctx context.Context) string {
	actor, _ := in.BrowserSession(ctx)
	return actor.User.DisplayName
}
func plan(p in.Plan, code string) in.Plan {
	if p.PermissionCode == code {
		return p
	}
	return p.Related[code]
}
func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func fingerprint(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return digest(data)
}
func pointer[T any](v T) *T { return &v }
func nonempty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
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
func (p page) offset() int { return int(p.number-1) * int(p.size) }

func status(s string) pb.DeviceStatus {
	return pb.DeviceStatus(pb.DeviceStatus_value["DEVICE_STATUS_"+s])
}
func label(x pg.Device) *pb.DeviceLabel {
	return &pb.DeviceLabel{DeviceId: x.ID, DeviceCode: x.Code, Name: x.Name, Version: x.Version, MembershipVersion: x.MembershipVersion, CatalogStamp: x.Stamp}
}
func groupLabel(g pg.GroupLabel) *pb.GroupLabel { return &pb.GroupLabel{GroupId: g.ID, Name: g.Name} }
func changes(diff []d.Change) []*pb.Difference {
	var r []*pb.Difference
	for _, c := range diff {
		r = append(r, &pb.Difference{Field: c.Field, Before: c.Before, After: c.After})
	}
	return r
}

// A preview is a server-owned snapshot. The token is an opaque reference,
// never an authorization grant and never part of the durable operation log.
type preview struct {
	Actor, Session, Action       string
	Expires                      time.Time
	Access                       []string
	Profile                      d.Profile
	Target                       *pb.Target
	Matches, OldKey              string
	CodePresent                  bool
	Group                        pg.GroupLabel
	GroupVersion, MemberRevision int64
	Impact                       string
	Reason                       string
	Difference                   bool
	Batch                        *batch
}

func (s *Service) save(ctx context.Context, p in.Plan, x *preview) (string, *timestamppb.Timestamp, error) {
	token := uuid.NewString()
	ttl := 5 * time.Minute
	if p.PermissionCode == a.DeviceImport {
		ttl = 15 * time.Minute
	}
	expiry := time.Now().UTC().Add(ttl).Truncate(time.Microsecond)
	if p.NextChangeAt != nil && expiry.After(*p.NextChangeAt) {
		expiry = *p.NextChangeAt
	}
	if user, ok := in.BrowserSession(ctx); ok && !user.AbsoluteExpiresAt.IsZero() && expiry.After(user.AbsoluteExpiresAt) {
		expiry = user.AbsoluteExpiresAt
	}
	if !expiry.After(time.Now()) {
		return "", nil, stale()
	}
	x.Actor = p.Subject.ID
	x.Session = in.SessionKey(ctx)
	x.Action = p.PermissionCode
	x.Expires = expiry
	for _, b := range p.Branches {
		x.Access = append(x.Access, groupKeys(b)...)
	}
	data, err := json.Marshal(x)
	if err != nil {
		return "", nil, err
	}
	ttl = time.Until(expiry)
	if ttl < time.Millisecond {
		return "", nil, stale()
	}
	pipe := s.cache.TxPipeline()
	pipe.Set(ctx, "device:preview:"+token, data, ttl)
	if x.Batch != nil && p.PermissionCode == a.DeviceImport {
		pipe.Set(ctx, "device:rows:"+x.Batch.ID, token, ttl)
	}
	if _, err = pipe.Exec(ctx); err != nil {
		return "", nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	return token, timestamppb.New(expiry), nil
}
func (s *Service) load(ctx context.Context, p in.Plan, token string) (*preview, error) {
	if !valid(token) {
		return nil, invalid("previewToken")
	}
	data, err := s.cache.Get(ctx, "device:preview:"+token).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, stale()
	}
	var x preview
	if err != nil || json.Unmarshal(data, &x) != nil {
		return nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	if x.Actor != p.Subject.ID || x.Session != in.SessionKey(ctx) || x.Action != p.PermissionCode || !time.Now().Before(x.Expires) {
		return nil, stale()
	}
	return &x, nil
}

// Scope group identities are immutable. Runtime resolution may remove a
// deleted ID from an identifier list (including an earlier item of this
// batch). Match persisted groups, not that shrinking list. Reconfiguration
// creates new group IDs and therefore cannot widen a confirmed selection.
func groupKeys(b in.Branch) []string {
	var keys []string
	for _, binding := range b.Required {
		if len(binding.Groups) == 0 {
			keys = append(keys, fingerprint([]any{b.GrantID, b.GrantVersion, b.RoleVersion, b.From, b.Until, binding.Generation}))
		}
		for _, group := range binding.Groups {
			id := group.ID
			if id == "" {
				id = fingerprint(group.Conditions)
			}
			keys = append(keys, fingerprint([]any{b.GrantID, b.GrantVersion, b.RoleVersion, b.From, b.Until, binding.Generation, id}))
		}
	}
	return keys
}
func sourceBound(p in.Plan, access []string) in.Plan {
	originals := make(map[string]bool, len(access))
	for _, v := range access {
		originals[v] = true
	}
	var branches []in.Branch
	for _, b := range p.Branches {
		keep := true
		for _, key := range groupKeys(b) {
			if !originals[key] {
				keep = false
				break
			}
		}
		if keep {
			branches = append(branches, b)
		}
	}
	p.Branches = branches
	return p
}

func uniqueStrings(values []string, key string, max int, ids bool) error {
	if len(values) > 100 {
		return invalid(key)
	}
	seen := map[string]bool{}
	for i, s := range values {
		val, ok := d.Text(s, true, max)
		if !ok || seen[val] || ids && !valid(s) {
			return invalid(fmt.Sprintf("%s[%d]", key, i))
		}
		seen[val] = true
		values[i] = val
	}
	return nil
}
func dates(q *pg.Query, field string, from, until *timestamppb.Timestamp) error {
	if from != nil && until != nil && !until.AsTime().After(from.AsTime()) {
		return invalid("until")
	}
	if from != nil {
		q.And(field + ">=" + q.Arg(from.AsTime()))
	}
	if until != nil {
		q.And(field + "<" + q.Arg(until.AsTime()))
	}
	return nil
}
func statusName(s pb.DeviceStatus) string { return strings.TrimPrefix(s.String(), "DEVICE_STATUS_") }
