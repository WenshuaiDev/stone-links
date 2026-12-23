package application

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

// In-memory ports exercise authorization at both decision points. Embedding
// unused capabilities makes accidental network/storage access fail the test.
type memoryStore struct {
	out.Store
	user  domain.User
	audit []out.Audit
}

func (s *memoryStore) ByID(context.Context, string) (domain.User, error) { return s.user, nil }
func (s *memoryStore) ByName(context.Context, string) (domain.User, error) {
	return domain.User{}, domain.Fail("USER_NOT_FOUND")
}
func (s *memoryStore) Append(_ context.Context, event out.Audit) error {
	s.audit = append(s.audit, event)
	return nil
}

type memoryCache struct {
	out.Cache
	session           out.Session
	renewed, released int
}

func (c *memoryCache) Read(context.Context, string) (out.Session, error) { return c.session, nil }
func (c *memoryCache) Renew(context.Context, string, out.Session, time.Duration) error {
	c.renewed++
	return nil
}
func (c *memoryCache) IP(context.Context, string, string, int, time.Duration) error { return nil }
func (c *memoryCache) Reserve(context.Context, string, string, int, time.Duration) (out.Reservation, error) {
	return out.Reservation{}, nil
}
func (c *memoryCache) Release(context.Context, out.Reservation) error { c.released++; return nil }

type verifier struct {
	out.PasswordHasher
	checked int
	err     error
}

func (*verifier) Normalize(s string) string { return s }
func (h *verifier) Verify(context.Context, string, string) (bool, error) {
	h.checked++
	return false, h.err
}

func TestG05S11PrincipalAndClock(t *testing.T) {
	now := time.Unix(10000000, 0)
	actor := domain.User{ID: newID(), Role: domain.Admin, Status: domain.Enabled, AuthVersion: 7, PasswordHash: "present"}
	store := &memoryStore{user: actor}
	m := in.Meta{SID: secret(), CSRF: secret(), RequestID: newID()}
	cache := &memoryCache{session: out.Session{UserID: actor.ID, AuthVersion: 7, CSRF: m.CSRF, AbsoluteExpiresAt: now.UnixMilli() + 1}}
	svc := New(store, cache, nil, func() time.Time { return now }, slog.New(slog.NewTextHandler(io.Discard, nil)), Policy{})
	p, err := svc.Authenticate(context.Background(), m, in.ListUsers, "")
	if err != nil || cache.renewed != 1 || p.User.ID != actor.ID {
		t.Fatal("authorized read failed")
	}
	if _, err = svc.Authenticate(context.Background(), m, "UnknownOperation", ""); failureReason(err) != "FORBIDDEN" {
		t.Fatal("unregistered operation permitted")
	}
	unknown := p
	unknown.User.Role = "UNDOCUMENTED"
	if svc.authorize(unknown, in.GetMe, "") == nil {
		t.Fatal("unknown role permitted")
	}
	m.Principal = p
	actor.Role = domain.Member
	if failureReason(svc.recheck(m, map[string]domain.User{actor.ID: actor}, in.DisableUser, newID())) != "FORBIDDEN" {
		t.Fatal("stale middleware role reused")
	}
	actor.AuthVersion++
	if failureReason(svc.recheck(m, map[string]domain.User{actor.ID: actor}, in.DisableUser, newID())) != "SESSION_INVALID" {
		t.Fatal("stale middleware version reused")
	}
	now = now.Add(time.Millisecond)
	if _, err = svc.Authenticate(context.Background(), m, in.GetMe, ""); failureReason(err) != "SESSION_INVALID" || cache.renewed != 1 {
		t.Fatal("deadline inclusive or denial renewed")
	}
	if len(store.audit) != 2 {
		t.Fatal("missing denial event")
	}
}

func TestPlaceholderAndInternalFailureRelease(t *testing.T) {
	store, cache, h := &memoryStore{}, &memoryCache{}, &verifier{}
	svc := New(store, cache, h, time.Now, slog.New(slog.NewTextHandler(io.Discard, nil)), Policy{})
	for _, want := range []string{"INVALID_CREDENTIALS", "DEPENDENCY_UNAVAILABLE"} {
		_, err := svc.Login(context.Background(), in.Meta{}, "nonexistent", secret())
		if failureReason(err) != want {
			t.Fatal("unrecognized account leaked")
		}
		h.err = domain.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if h.checked != 2 || cache.released != 1 {
		t.Fatal("dummy check or release violated")
	}
}

func TestMethodPermissionsUseExplicitRoleGrants(t *testing.T) {
	svc := New(nil, nil, nil, time.Now, nil, Policy{})
	for method, code := range methodPermissions {
		if _, ok := svc.policy.Catalog.Permissions[code]; !ok {
			t.Fatalf("unregistered action %s for %s", code, method)
		}
	}
	p := in.Principal{AuthVersion: 1}
	p.User = in.User{ID: newID(), Role: domain.Admin, Status: domain.Enabled, PasswordSet: true}
	// An admin without the declared action must never pass by virtue of
	// administrative status. A stale session cannot grant protected actions.
	delete(svc.policy.Catalog.Roles, access.AdminRole)
	p.Permissions = []string{access.RoleRead}
	if failureReason(svc.authorize(p, "ListRoles", "")) != "FORBIDDEN" {
		t.Fatal("admin bypassed the declared action list")
	}
	if err := svc.authorize(p, in.GetMe, ""); err != nil {
		t.Fatal("lost the additive member role", err)
	}
	delete(svc.policy.Catalog.Roles, access.MemberRole)
	if failureReason(svc.authorize(p, in.GetMe, "")) != "FORBIDDEN" {
		t.Fatal("self prefix bypassed role declaration")
	}
}
