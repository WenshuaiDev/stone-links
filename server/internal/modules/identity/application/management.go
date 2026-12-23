package application

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
	"strings"
	"time"
	"unicode/utf8"
)

var sensitiveText = regexp.MustCompile("(?i)(password|passwd|secret|token|csrf|cookie|bearer|密钥|口令|密码[：:]|@|[0-9]{7,}|[A-Za-z0-9_-]{32,})")

func safeReason(text string) string {
	if sensitiveText.MatchString(text) {
		return "已隐藏敏感信息"
	}
	return strings.TrimSpace(text)
}
func validReason(reason string) bool {
	return d.ValidText(reason) && strings.TrimSpace(reason) != "" && utf8.RuneCountInString(strings.TrimSpace(reason)) <= 256
}
func confirmable(op string) bool {
	switch op {
	case in.EnableUser, "SetRolePermissions", "EnableRole", "DisableRole", "DeleteRole", "CreateGrant", "BatchCreateGrants", "ReplaceGrant", "SuspendGrant", "ResumeGrant", "RevokeGrant", "BatchRevokeGrants":
		return true
	}
	return false
}

type proof struct {
	Input, Impact string
	Until         time.Time
}
type change struct {
	actor resolved
	*view
	m       in.Meta
	req     in.Request
	preview bool
	proof   proof
	impact  in.Preview
	facts   map[string]string
}

func (s *Service) proofFor(ctx context.Context, token string) (proof, error) {
	var p proof
	if token == "" {
		return p, d.Invalid("previewToken")
	}
	if !validSecret(token) {
		return p, nil
	}
	raw, err := s.cache.Preview(ctx, token)
	if err != nil {
		return p, err
	}
	if raw != "" && json.Unmarshal([]byte(raw), &p) != nil {
		return p, d.Fail("PREVIEW_STALE")
	}
	return p, nil
}
func (c *change) bind() error {
	if c.req.Operation != in.EnableUser && !validReason(c.req.Reason) {
		return d.Invalid("reason")
	}
	c.req.Reason = strings.TrimSpace(c.req.Reason)
	c.req.PreviewToken = ""
	c.impact.AuthorizationVersion = c.state.Revision
	if c.state.Revision == math.MaxInt64 {
		return d.Fail("VERSION_EXHAUSTED")
	}
	c.facts = map[string]string{}
	fp := d.Digest([]any{c.actor.revision, c.req, c.m.SID, c.m.Principal.User.ID, c.m.Principal.AuthVersion, c.state.Revision, c.state.CatalogDigest})
	if c.preview {
		c.proof.Input = fp
		c.proof.Until = c.state.At.Add(5 * time.Minute)
	} else if c.proof.Input != fp || !c.state.At.Before(c.proof.Until) {
		return d.Fail("PREVIEW_STALE")
	}
	c.limit(c.actor.next)
	c.limit(c.state.SensitiveUntil)
	c.limit(&c.m.Principal.AbsoluteExpiresAt)
	return nil
}
func (c *change) limit(at *time.Time) {
	if at != nil && c.state.At.Before(*at) && at.Before(c.proof.Until) {
		c.proof.Until = *at
	}
}
func (c *change) confirm() error {
	now, e := c.tx.Clock()
	if e != nil {
		return e
	}
	if !now.Before(c.proof.Until) {
		return d.Fail("PREVIEW_STALE")
	}
	fp := d.Digest([]any{c.impact, c.facts})
	if c.preview {
		c.proof.Impact = fp
		return nil
	}
	if fp != c.proof.Impact {
		return d.Fail("PREVIEW_STALE")
	}
	return nil
}
func (c *change) event(target, kind string, version int64, effect bool) out.Audit {
	ev := event(c.m, c.req.Operation, target)
	ev.TargetType = kind
	ev.Category = "AUTHORIZATION"
	ev.Reason = safeReason(c.req.Reason)
	ev.VersionBefore = version - 1
	ev.VersionAfter = version
	ev.RevisionBefore = c.state.Revision
	ev.RevisionAfter = c.state.Revision
	if effect {
		ev.RevisionAfter++
	}
	ev.Summary = map[string]any{"effectiveAdded": c.impact.EffectiveAdded, "effectiveRemoved": c.impact.EffectiveRemoved, "added": c.impact.Added, "removed": c.impact.Removed, "requiresRebind": c.impact.RequiresRebind, "affectedSubjects": c.impact.AffectedSubjects, "affectedGrants": c.impact.AffectedGrants, "revisionBefore": ev.RevisionBefore, "revisionAfter": ev.RevisionAfter, "versionBefore": ev.VersionBefore, "versionAfter": ev.VersionAfter}
	return ev
}
func page(q in.Request) out.Page {
	return out.Page{Limit: q.PageSize, Offset: int64(q.Page-1) * int64(q.PageSize), Keyword: q.Keyword}
}
func pageOf[T any](all []T, q in.Request, r *in.Response) []T {
	p := page(q)
	r.Total = int64(len(all))
	start := min(p.Offset, r.Total)
	return all[start:min(start+int64(p.Limit), r.Total)]
}

// Resolve indirect targets in the database under the authorization guard.
// Grant mutations lock only their own subjects, not every holder of a role.
func lockChange(tx out.Tx, actor string, req in.Request) (d.User, error) {
	var users, roles, grants []string
	roleChange := false
	switch req.Operation {
	case "CreateGrant", "BatchCreateGrants":
		for _, sub := range append(slices.Clone(req.Subjects), req.Subject) {
			if sub.Kind == d.UserKind && d.ValidID(sub.ID) {
				users = append(users, sub.ID)
			}
		}
		if d.ValidID(req.Draft.RoleID) {
			roles = []string{req.Draft.RoleID}
		}
	case "ReplaceGrant", "SuspendGrant", "ResumeGrant", "RevokeGrant":
		grants = []string{req.ID}
	case "BatchRevokeGrants":
		for _, item := range req.Items {
			if d.ValidID(item.ID) {
				grants = append(grants, item.ID)
			}
		}
	case "UpdateRole", "SetRolePermissions", "EnableRole", "DisableRole", "DeleteRole", "CopyRole":
		roleChange = req.Operation != "CopyRole"
		roles = []string{req.ID}
	}
	return tx.LockAuthorization(actor, users, roles, grants, roleChange)
}

func (s *Service) Manage(ctx context.Context, m in.Meta, action string, req in.Request) (result in.Response, err error) {
	defer s.failed(ctx, m, action, req.ID, &err)
	if ctx.Value(resolving{}) != nil {
		return in.Response{}, d.Fail("FORBIDDEN")
	}
	if req.ID != "" && !d.ValidID(req.ID) {
		return result, d.Invalid("id")
	}
	preview := action == "PreviewChange"
	if preview {
		if !confirmable(req.Operation) || req.PreviewToken != "" {
			return result, d.Invalid("operation")
		}
	} else {
		req.Operation = action
	}
	op := req.Operation
	if err = checkPrincipal(m.Principal, op); err != nil {
		return result, err
	}
	if strings.HasPrefix(op, "List") {
		if req.Page == 0 {
			req.Page = 1
		}
		if req.PageSize == 0 {
			req.PageSize = 20
		}
		if req.Page < 1 || req.Page > 1000000 || req.PageSize < 1 || req.PageSize > 100 {
			return result, d.Invalid("page")
		}
		if !d.ValidText(req.Keyword) || utf8.RuneCountInString(strings.TrimSpace(req.Keyword)) > 64 {
			return result, d.Invalid("keyword")
		}
		req.Keyword = strings.TrimSpace(req.Keyword)
		result.Page = req.Page
		result.PageSize = req.PageSize
	}
	readOnly := readMethod(op) || op == "InspectAccess" || op == "ValidateScope"
	run := s.store.Guarded
	if readOnly || preview {
		run = s.store.View
	}
	c := change{m: m, req: req, preview: preview}
	if !preview && confirmable(op) {
		c.proof, err = s.proofFor(ctx, req.PreviewToken)
		if err != nil {
			return result, err
		}
	}
	err = run(ctx, func(tx out.Tx) error {
		var u d.User
		var e error
		if readOnly || preview {
			u, e = tx.ReadUser(m.Principal.User.ID)
		} else {
			u, e = lockChange(tx, m.Principal.User.ID, req)
		}
		if e != nil {
			return e
		}
		c.view, e = s.open(ctx, tx)
		if e != nil {
			return e
		}
		c.actor, e = c.browser(m.Principal, u)
		if e != nil {
			return e
		}
		if e = c.permit(); e != nil {
			return e
		}
		c.m.Principal.User = public(u)
		switch op {
		case "ListRoles", "GetRole", "GetRolePermissions", "CreateRole", "UpdateRole", "CopyRole", "SetRolePermissions", "EnableRole", "DisableRole", "DeleteRole":
			return c.role(&result)
		case "ListPermissions", "ListScopeDefinitions", "ListScopeOptions", "ValidateScope", "ListGrantSubjects":
			return c.directory(&result)
		case "ListGrants", "GetGrant":
			return c.readGrants(&result)
		case "CreateGrant", "BatchCreateGrants", "ReplaceGrant", "SuspendGrant", "ResumeGrant", "RevokeGrant", "BatchRevokeGrants":
			err := c.grants(&result)
			// A previously confirmed input whose referenced targets have
			// disappeared must be previewed again before resubmission.
			if !preview && err != nil && failureReason(err) == "SCOPE_STALE" {
				return d.Fail("PREVIEW_STALE")
			}
			return err
		case "GetMyPermissions", "GetEffectivePermissions", "InspectAccess":
			return c.inspect(&result)
		case "ListAuthorizationAudits", "GetAuthorizationAudit":
			return c.audits(&result)
		case in.EnableUser:
			if !preview {
				return d.Fail("FORBIDDEN")
			}
			return c.userImpact()
		}
		return d.Fail("FORBIDDEN")
	})
	if err != nil {
		return in.Response{}, err
	}
	if preview {
		c.impact.PreviewToken = secret()
		c.impact.ExpiresAt = c.proof.Until
		data, _ := json.Marshal(c.proof)
		if err = s.cache.StorePreview(ctx, c.impact.PreviewToken, string(data), c.proof.Until); err != nil {
			return in.Response{}, err
		}
		return in.Response{Preview: &c.impact}, nil
	}
	if op == "GetEffectivePermissions" || op == "InspectAccess" || op == "GetGrant" || op == "GetRolePermissions" {
		ev := event(m, op, req.ID)
		if op == "GetGrant" {
			ev.TargetType = "GRANT"
			ev.Subject = result.Grant.Subject.Subject
		}
		if op == "GetRolePermissions" {
			ev.TargetType = "ROLE"
		}
		if op == "InspectAccess" {
			ev.Subject = req.Subject
			ev.Summary["permission"] = req.PermissionCode
			ev.Summary["decision"] = result.Inspection.Decision
		}
		if op == "GetEffectivePermissions" {
			ev.Subject = result.Access.Subject.Subject
		}
		s.report(ctx, ev)
	}
	if op == "ListAuthorizationAudits" || op == "GetAuthorizationAudit" {
		s.log.Info("audit projection read", "requestId", m.RequestID, "actor", m.Principal.User.ID, "category", req.Category, "action", op)
	}
	return result, nil
}

// Only the decoded request decides which candidate view is being used.
// A preview passes through exactly this same policy with its nested operation.
func (c *change) permit() error {
	q := c.req
	code, ok := methodPermissions[q.Operation]
	if !ok {
		return d.Fail("FORBIDDEN")
	}
	switch q.Operation {
	case "ListRoles", "GetRolePermissions", "ListPermissions":
		if q.Intent == "" {
			if q.GrantID != "" || q.Kind != "" {
				return d.Invalid("intent")
			}
			code = access.RoleRead
		} else {
			if q.Type != "" || q.Status != "" || q.Kind != "" && q.Kind != d.UserKind && q.Kind != d.ApplicationKind {
				return d.Invalid("kind")
			}
			switch {
			case q.Operation == "ListPermissions" && q.Intent == "INTENT_SIMULATE":
				code = access.GrantSimulate
			case q.Operation != "ListPermissions" && q.Intent == "INTENT_CREATE" && q.GrantID == "":
				code = access.GrantCreate
			case q.Operation == "GetRolePermissions" && q.Intent == "INTENT_UPDATE" && d.ValidID(q.GrantID):
				code = access.GrantUpdate
			default:
				return d.Invalid("intent")
			}
		}
	case "ListScopeDefinitions", "ListScopeOptions", "ValidateScope", "ListGrantSubjects":
		if q.Intent == "INTENT_UPDATE" && !d.ValidID(q.GrantID) || q.Intent != "INTENT_UPDATE" && q.GrantID != "" {
			return d.Invalid("grantId")
		}
		switch q.Intent {
		case "INTENT_CREATE":
			code = access.GrantCreate
		case "INTENT_UPDATE":
			code = access.GrantUpdate
		case "INTENT_INSPECT":
			code = access.GrantInspect
		case "INTENT_SIMULATE":
			code = access.GrantSimulate
		default:
			return d.Invalid("intent")
		}
	case "GetAuthorizationAudit":
		if c.actor.allows(access.AuditAuthorizationRead) || c.actor.allows(access.AuditSecurityRead) {
			return nil
		}
	case "ListAuthorizationAudits":
		code = auditPermission(q.Category)
		if code == "" {
			return d.Invalid("category")
		}
	case "CopyRole":
		if !c.actor.allows(access.RoleRead) || !c.actor.allows(access.RoleConfigure) {
			return d.Fail("FORBIDDEN")
		}
	}
	if code == "" || !c.actor.allows(code) {
		return d.Fail("FORBIDDEN")
	}
	return nil
}
func auditPermission(category string) string {
	switch category {
	case "AUDIT_CATEGORY_AUTHORIZATION":
		return access.AuditAuthorizationRead
	case "AUDIT_CATEGORY_SECURITY":
		return access.AuditSecurityRead
	}
	return ""
}
