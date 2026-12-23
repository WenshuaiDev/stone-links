package application

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func (v *view) findGrant(id string) (d.GrantRecord, error) {
	if !d.ValidID(id) {
		return d.GrantRecord{}, d.Invalid("id")
	}
	rows, _, err := v.tx.Grants(out.GrantQuery{ID: id})
	if err != nil {
		return d.GrantRecord{}, err
	}
	if len(rows) != 1 {
		return d.GrantRecord{}, d.Fail("TARGET_NOT_FOUND")
	}
	return rows[0], nil
}
func (c *change) readGrants(r *in.Response) error {
	q := c.req
	if q.Operation == "GetGrant" {
		g, e := c.findGrant(q.ID)
		if e != nil {
			return e
		}
		if e = c.prepare([]d.GrantRecord{g}); e != nil {
			return e
		}
		if _, e = c.evaluate(&g); e != nil {
			return e
		}
		r.Grant = &g
		return nil
	}
	if q.SubjectID != "" && !validSubject(d.Subject{Kind: q.Kind, Issuer: q.Issuer, ID: q.SubjectID}) {
		return d.Invalid("subjectId")
	}
	if q.RoleID != "" && !d.ValidID(q.RoleID) {
		return d.Invalid("roleId")
	}
	if q.From != nil && q.Until != nil && !q.From.Before(*q.Until) {
		return d.Invalid("until")
	}
	query := out.GrantQuery{Page: page(q), RoleID: q.RoleID, Module: q.Module, ScopeCode: q.ScopeCode, Status: q.Status, Subject: d.Subject{Kind: q.Kind, Issuer: q.Issuer, ID: q.SubjectID}, From: q.From, Until: q.Until, ExpiresBefore: q.ExpiresBefore, At: c.state.At}
	if q.EffectiveState != "" {
		query.Limit = 0
		query.Offset = 0
	}
	rows, total, e := c.tx.Grants(query)
	if e != nil {
		return e
	}
	if e = c.prepare(rows); e != nil {
		return e
	}
	r.Total = total
	for _, g := range rows {
		if _, e = c.evaluate(&g); e != nil {
			return e
		}
		if q.EffectiveState != "" && g.EffectiveState != q.EffectiveState {
			continue
		}
		var parts []string
		for _, b := range g.Bindings {
			if b.Mode == d.Global {
				parts = append(parts, b.PermissionCode+" 全局")
			} else {
				parts = append(parts, fmt.Sprintf("%s %d 组", b.PermissionCode, len(b.Groups)))
			}
		}
		g.ScopeSummary = strings.Join(parts, "、")
		if g.Kind == d.AdminGrant {
			g.ScopeSummary = "受保护的永久管理员资格"
		}
		g.Bindings = nil
		r.Grants = append(r.Grants, g)
	}
	if q.EffectiveState != "" {
		r.Grants = pageOf(r.Grants, q, r)
	}
	return nil
}
func (c *change) draft(role d.Role, sub d.Subject, input d.Draft) ([]d.Binding, error) {
	if !subValidForRole(role, input) {
		return nil, d.Fail("INVALID_ROLE_STATE")
	}
	if len(input.Bindings) == 0 || len(input.Bindings) != len(role.Associations) || len(input.Bindings) > 100 {
		return nil, d.Invalid("draft.bindings")
	}
	byCode := map[string]d.Binding{}
	for i, b := range input.Bindings {
		prefix := fmt.Sprintf("draft.bindings[%d]", i)
		gen := role.Associations[b.PermissionCode]
		p := c.policy.Catalog.Permissions[b.PermissionCode]
		if gen == "" || byCode[b.PermissionCode].PermissionCode != "" {
			return nil, d.Invalid(prefix + ".permissionCode")
		}
		if !slices.Contains(p.SubjectKinds, sub.Kind) {
			return nil, d.Fail("PROTECTED_OPERATION")
		}
		normalized, e := c.policy.Catalog.NormalizeBinding(b)
		if e != nil {
			var detail *d.Error
			if errors.As(e, &detail) {
				return nil, &d.Error{Reason: detail.Reason, Field: prefix + "." + detail.Field}
			}
			return nil, e
		}
		normalized.Generation = gen
		byCode[b.PermissionCode] = normalized
	}
	keys := slices.Sorted(maps.Keys(byCode))
	if err := c.policy.Catalog.ValidateRole(keys); err != nil {
		return nil, err
	}
	if _, ok := byCode[access.UserCreate]; ok && !d.HasCreateRead(byCode[access.UserRead]) {
		return nil, d.Invalid("draft.bindings")
	}
	var bindings []d.Binding
	for _, code := range keys {
		bindings = append(bindings, byCode[code])
	}
	if e := c.prepare([]d.GrantRecord{{Bindings: bindings}}); e != nil {
		return nil, e
	}
	for i, b := range bindings {
		for j, g := range b.Groups {
			for k, v := range g.Conditions {
				if _, _, err := c.validate(d.UserSubject(c.m.Principal.User.ID), sub, v, true); err != nil {
					var issue *d.Error
					if errors.As(err, &issue) {
						return nil, &d.Error{Reason: issue.Reason, Field: fmt.Sprintf("draft.bindings[%d].groups[%d].conditions[%d].parameters", i, j, k)}
					}
					return nil, err
				}
			}
		}
	}
	return bindings, nil
}
func subValidForRole(role d.Role, input d.Draft) bool {
	return role.Type == d.Custom && role.Status == d.RoleEnabled && len(role.Associations) > 0 && input.RoleID == role.ID
}
func sameTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}
func (c *change) grants(r *in.Response) error {
	q := c.req
	op := q.Operation
	at := c.state.At
	actor := c.m.Principal.User.ID
	create := op == "CreateGrant" || op == "BatchCreateGrants"
	rebind := create || op == "ReplaceGrant"
	batch := op == "BatchCreateGrants" || op == "BatchRevokeGrants"
	var subjects []d.Subject
	var items []in.GrantVersion
	if create {
		subjects = q.Subjects
		if !batch {
			subjects = []d.Subject{q.Subject}
		}
	} else {
		items = q.Items
		if !batch {
			items = []in.GrantVersion{{ID: q.ID, ExpectedVersion: q.ExpectedVersion}}
		}
	}
	if len(items)+len(subjects) < 1 || len(items)+len(subjects) > 50 {
		return d.Invalid("items")
	}
	seen := map[d.Subject]bool{}
	ids := map[string]bool{}
	var records []d.GrantRecord
	for i, sub := range subjects {
		if seen[sub] || !validSubject(sub) {
			return d.Invalid(fmt.Sprintf("subjects[%d]", i))
		}
		if sub == d.UserSubject(actor) {
			return d.Fail("SELF_OPERATION_FORBIDDEN")
		}
		seen[sub] = true
		records = append(records, d.GrantRecord{ID: newID(), Kind: d.CustomGrant, Status: d.Active, Version: 1, Subject: d.SubjectSummary{Subject: sub}, CreatedBy: actor, CreatedAt: at, UpdatedAt: at})
	}
	for i, item := range items {
		if ids[item.ID] || !d.ValidID(item.ID) || item.ExpectedVersion < 1 {
			return d.Invalid(fmt.Sprintf("items[%d]", i))
		}
		ids[item.ID] = true
		g, e := c.findGrant(item.ID)
		if e != nil {
			if batch && failureReason(e) == "TARGET_NOT_FOUND" {
				return d.Fail("FORBIDDEN")
			}
			return e
		}
		if g.Kind != d.CustomGrant {
			return d.Fail("PROTECTED_OPERATION")
		}
		if g.Subject.Subject == d.UserSubject(actor) {
			return d.Fail("SELF_OPERATION_FORBIDDEN")
		}
		if g.Version != item.ExpectedVersion {
			return d.Fail("VERSION_CONFLICT")
		}
		if g.Version == math.MaxInt64 {
			return d.Fail("VERSION_EXHAUSTED")
		}
		g.Version++
		g.UpdatedAt = at
		g.BatchID = ""
		records = append(records, g)
		seen[g.Subject.Subject] = true
	}
	if batch {
		r.BatchID = newID()
	}
	if err := c.bind(); err != nil {
		return err
	}
	c.impact.AffectedSubjects = int64(len(seen))
	c.impact.AffectedGrants = int64(len(records))
	var role d.Role
	var e error
	if rebind {
		if q.Draft.ExpectedRoleVersion < 1 {
			return d.Invalid("draft.expectedRoleVersion")
		}
		role, e = c.findRole(q.Draft.RoleID)
		if e != nil {
			return e
		}
		if role.Type != d.Custom {
			return d.Fail("PROTECTED_OPERATION")
		}
		if role.Version != q.Draft.ExpectedRoleVersion {
			return d.Fail("VERSION_CONFLICT")
		}
		if !subValidForRole(role, q.Draft) {
			return d.Fail("INVALID_ROLE_STATE")
		}
		c.facts["role"] = d.Digest([]any{role.Version, role.Associations})
		if !create && q.Draft.ValidFrom == nil {
			return d.Invalid("draft.validFrom")
		}
		c.limit(q.Draft.ValidFrom)
		c.limit(q.Draft.ValidUntil)
	}
	noExpiry := false
	before := slices.Clone(records)
	for i := range records {
		g := &records[i]
		sub := g.Subject.Subject
		g.BatchID = r.BatchID
		expired := g.ValidUntil != nil && !at.Before(*g.ValidUntil)
		if !create {
			c.limit(&g.ValidFrom)
			c.limit(g.ValidUntil)
		}
		if g.Status == d.Revoked {
			return d.Fail("INVALID_GRANT_STATE")
		}
		if op != "RevokeGrant" && op != "BatchRevokeGrants" && expired {
			return d.Fail("INVALID_GRANT_STATE")
		}
		if rebind || op == "ResumeGrant" {
			g.Subject, e = c.lookup(sub)
			if e != nil {
				return e
			}
			if !g.Subject.Available {
				if batch {
					return d.Fail("FORBIDDEN")
				}
				return d.Fail("INVALID_GRANT_STATE")
			}
			facts, err := c.factsFor(sub)
			if err != nil {
				return err
			}
			c.facts[fmt.Sprint(i)] = d.Digest([]any{facts, g.Subject.AuthVersion})
		}
		switch op {
		case "CreateGrant", "BatchCreateGrants", "ReplaceGrant":
			if !create && (g.Role.ID != role.ID || g.Status != d.Active) {
				return d.Fail("INVALID_GRANT_STATE")
			}
			from := at
			if q.Draft.ValidFrom != nil {
				from = q.Draft.ValidFrom.UTC()
			}
			until := q.Draft.ValidUntil
			if from.Year() < 1 || from.Nanosecond()%1000 != 0 || until != nil && (!from.Before(*until) || !at.Before(*until) || until.Nanosecond()%1000 != 0) {
				return d.Invalid("draft.validUntil")
			}
			if until == nil {
				noExpiry = true
			}
			bindings, err := c.draft(role, sub, q.Draft)
			if err != nil {
				return err
			}
			if !create && g.ValidFrom.Equal(from) && sameTime(g.ValidUntil, until) && d.Overlap(g.Bindings, bindings) {
				return d.Invalid("draft")
			}
			g.Role = role.RoleRef
			g.RoleStatus = role.Status
			g.Current = role.Associations
			g.Bindings = bindings
			g.ValidFrom = from
			g.ValidUntil = until
			g.Remark = safeReason(c.req.Reason)
			duplicate, err := c.tx.Duplicate(*g)
			if err != nil {
				return err
			}
			if duplicate {
				return d.Fail("DUPLICATE_GRANT")
			}
		case "SuspendGrant":
			if g.Status != d.Active {
				return d.Fail("INVALID_GRANT_STATE")
			}
			g.Status = d.Suspended
		case "ResumeGrant":
			if g.Status != d.Suspended {
				return d.Fail("INVALID_GRANT_STATE")
			}
			role, err := c.findRole(g.Role.ID)
			if err != nil {
				return err
			}
			if role.Status != d.RoleEnabled {
				return d.Fail("INVALID_ROLE_STATE")
			}
			for _, b := range g.Bindings {
				if b.Generation != role.Associations[b.PermissionCode] {
					return d.Fail("SCOPE_STALE")
				}
			}
			if len(g.Bindings) != len(role.Associations) {
				return d.Fail("SCOPE_STALE")
			}
			if _, err = c.draft(role, sub, d.Draft{RoleID: g.Role.ID, Bindings: g.Bindings}); err != nil {
				return err
			}
			g.Status = d.Active
		case "RevokeGrant", "BatchRevokeGrants":
			g.Status = d.Revoked
			g.RevokedAt = &at
			g.RevokedBy = actor
		default:
			return d.Fail("FORBIDDEN")
		}
	}
	diffs, e := c.grantImpact(before, records)
	if e != nil {
		return e
	}
	if noExpiry {
		c.impact.Warnings = append(c.impact.Warnings, "长期授权，无自动截止时间")
	}
	if batch {
		c.impact.Warnings = append(c.impact.Warnings, "整批同时生效，任一项失败则全部回滚")
	}
	for _, code := range c.impact.Added {
		p := c.policy.Catalog.Permissions[code]
		if len(p.Dependencies) > 0 {
			c.impact.Warnings = append(c.impact.Warnings, code+" 受同一授权内的依赖范围限制")
		}
	}
	if e = c.confirm(); e != nil || c.preview {
		return e
	}
	for i, g := range records {
		if e = c.tx.SaveGrant(g, actor, rebind); e != nil {
			return e
		}
		audit := c.event(g.ID, "GRANT", g.Version, true)
		audit.Subject = g.Subject.Subject
		audit.GrantID = g.ID
		audit.RoleID = g.Role.ID
		audit.BatchID = r.BatchID
		audit.Summary["roleId"] = g.Role.ID
		audit.Summary["status"] = g.Status
		audit.Summary["added"] = diffs[i].added
		audit.Summary["removed"] = diffs[i].removed
		audit.Summary["bindingsBefore"] = d.Digest(before[i].Bindings)
		audit.Summary["bindingsAfter"] = d.Digest(g.Bindings)
		audit.Summary["bindingCount"] = len(g.Bindings)
		// Preserve both sides of the scope and time change without recording
		// input parameters, object IDs or the preview token.
		scopes := map[string]any{"before": scopeCounts(before[i].Bindings), "after": scopeCounts(g.Bindings), "changed": diffs[i].changed}
		if !create {
			scopes["previousValidFrom"] = before[i].ValidFrom
			scopes["previousValidUntil"] = before[i].ValidUntil
		}
		audit.Summary["scopes"] = scopes
		audit.Summary["validFrom"] = g.ValidFrom
		audit.Summary["validUntil"] = g.ValidUntil
		if e = c.tx.Append(c.ctx, audit); e != nil {
			return e
		}
	}
	// An entire batch can cross an expiry boundary while saving its last
	// items. Roll it back if the preview is no longer valid.
	if e = c.confirm(); e != nil {
		return e
	}
	if e = c.tx.Advance(); e != nil {
		return e
	}
	if e = c.prepare(records); e != nil {
		return e
	}
	for i := range records {
		if _, e = c.evaluate(&records[i]); e != nil {
			return e
		}
	}
	if batch {
		r.Grants = records
	} else {
		r.Grant = &records[0]
	}
	return nil
}
func (c *change) factsFor(sub d.Subject) (map[string]string, error) { return c.view.facts(sub) }
