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
	tx    *memoryTx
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
	actor := domain.User{ID: newID(), Status: domain.Enabled, AuthVersion: 7, PasswordHash: "present"}
	store := &memoryStore{user: actor}
	m := in.Meta{SID: secret(), CSRF: secret(), RequestID: newID()}
	cache := &memoryCache{session: out.Session{IssuedRevision: 1, UserID: actor.ID, AuthVersion: 7, CSRF: m.CSRF, AbsoluteExpiresAt: now.UnixMilli() + 1}}
	svc := New(store, cache, nil, func() time.Time { return now }, slog.New(slog.NewTextHandler(io.Discard, nil)), Policy{})
	store.tx = &memoryTx{user: actor, digest: svc.policy.Catalog.Digest, now: now}
	p, err := svc.Authenticate(context.Background(), m, in.ListUsers, "")
	if err != nil || cache.renewed != 1 || p.User.ID != actor.ID {
		t.Fatal("authorized read failed")
	}
	if _, err = svc.Authenticate(context.Background(), m, "UnknownOperation", ""); failureReason(err) != "FORBIDDEN" {
		t.Fatal("unregistered operation permitted")
	}
	p.Permissions = append(p.Permissions, access.UserDisable)
	v, e := svc.open(context.Background(), store.tx)
	if e != nil {
		t.Fatal(e)
	}
	r, e := v.browser(p, actor)
	if e != nil || r.allows(access.UserDisable) {
		t.Fatal("stale request permission trusted")
	}
	actor.AuthVersion++
	if _, e = v.browser(p, actor); failureReason(e) != "SESSION_INVALID" {
		t.Fatal("stale authentication version")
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

type memoryTx struct {
	out.Tx
	user   domain.User
	digest string
	now    time.Time
}

func (s *memoryStore) View(_ context.Context, fn func(out.Tx) error) error { return fn(s.tx) }
func (t *memoryTx) State() (out.State, error) {
	return out.State{At: t.now, Revision: 1, BrowserMinRevision: 1, CatalogDigest: t.digest}, nil
}
func (t *memoryTx) ReadUser(string) (domain.User, error)           { return t.user, nil }
func (t *memoryTx) VisibleUsers([]string) (map[string]bool, error) { return nil, nil }
func (t *memoryTx) Grants(out.GrantQuery) ([]domain.GrantRecord, int64, error) {
	g := domain.GrantRecord{ID: "g", AcceptedRoleVersion: 1, Status: domain.Active, RoleStatus: domain.RoleEnabled, Current: map[string]string{}, Introduced: map[string]int64{}}
	for _, code := range []string{access.SelfRead, access.SelfLogout, access.UserRead} {
		b := domain.Binding{Mode: domain.Global, Generation: code, PermissionCode: code}
		if code == access.UserRead {
			b.Mode = domain.Scoped
			b.Groups = []domain.Group{{Conditions: []domain.Condition{{ScopeCode: access.AllAccounts, ScopeVersion: 1, Parameters: domain.Parameters{None: &struct{}{}}}}}}
		}
		g.Current[code] = code
		g.Introduced[code] = 1
		g.Bindings = append(g.Bindings, b)
	}
	return []domain.GrantRecord{g}, 1, nil
}
func (c *memoryCache) Delete(context.Context, string) error { return nil }

func TestMethodPermissionsUseExplicitRoleGrants(t *testing.T) {
	svc := New(nil, nil, nil, time.Now, nil, Policy{})
	for method, code := range methodPermissions {
		if code != "" && svc.policy.Catalog.Permissions[code].Code == "" {
			t.Fatalf("invalid action %s for %s", code, method)
		}
		c := change{req: in.Request{Operation: method}}
		if c.permit() == nil {
			t.Fatalf("unbound subject could call %s", method)
		}
	}
}
