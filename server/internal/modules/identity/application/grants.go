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

// UPDATE helpers are scoped to the original assignment. In particular
// the grant identifier is not a capability to browse other roles or people.
func (c *change) editableGrant() (d.GrantRecord, error) {
	g, err := c.findGrant(c.req.GrantID)
	if err != nil {
		return g, err
	}
	if g.Subject.Subject == c.actor.subject.Subject || g.RoleStatus != d.RoleEnabled || len(g.Current) == 0 {
		return g, d.Fail("TARGET_NOT_FOUND")
	}
	if g.Subject.Kind == d.ApplicationKind {
		g.Subject, err = c.lookup(g.Subject.Subject)
		if err != nil {
			return g, err
		}
	}
	if !slices.Contains(c.grantActions(g), access.GrantUpdate) {
		return g, d.Fail("PROTECTED_OPERATION")
	}
	return g, nil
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
		g.AllowedActions = c.grantActions(g)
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
		g.AllowedActions = c.grantActions(g)
		g.Bindings = nil
		r.Grants = append(r.Grants, g)
	}
	if q.EffectiveState != "" {
		r.Grants = pageOf(r.Grants, q, r)
	}
	return nil
}

func (c *change) grantActions(g d.GrantRecord) []string {
	if g.Role.SystemManaged || g.Protected && !c.actor.allows(access.GrantManageProtected) {
		return nil
	}
	var actions []string
	add := func(code string) {
		if c.actor.allows(code) {
			actions = append(actions, code)
		}
	}
	if g.RoleStatus == d.RoleEnabled && len(g.Current) > 0 {
		add(access.GrantCreate)
	}
	if g.Status == d.Revoked || g.Subject.Subject == c.actor.subject.Subject {
		return actions
	}
	add(access.GrantRevoke)
	if g.ValidUntil != nil && !c.state.At.Before(*g.ValidUntil) {
		return actions
	}
	if g.Status == d.Active {
		add(access.GrantSuspend)
		if g.Subject.Available {
			add(access.GrantUpdate)
		}
	} else if g.Status == d.Suspended && g.Subject.Available && g.RoleStatus == d.RoleEnabled && len(g.Current) > 0 && len(g.MissingPermissions) == 0 && !slices.Contains(g.Causes, "INVALID_SCOPE") {
		add(access.GrantResume)
	}
	return actions
}

// Expand every association from the locked role. Only scope restrictions
// come from the caller. No subset of the role can be confirmed.
func (v *view) draft(role d.Role, actor, sub d.Subject, input d.Draft, protected bool) ([]d.Binding, error) {
	if !subValidForRole(role, input) {
		return nil, d.Fail("INVALID_ROLE_STATE")
	}
	if role.Protected && !protected {
		return nil, d.Fail("PROTECTED_OPERATION")
	}
	indices := map[string]int{}
	paths := map[string]int{}
	for i, item := range input.Scopes {
		if _, seen := indices[item.RolePermissionID]; seen || !d.ValidID(item.RolePermissionID) {
			return nil, d.Invalid(fmt.Sprintf("draft.scopes[%d].rolePermissionId", i))
		}
		indices[item.RolePermissionID] = i
		paths[item.RolePermissionID] = i
	}
	codes := slices.Sorted(maps.Keys(role.Associations))
	if role.SystemManaged {
		if !slices.Equal(codes, v.policy.Catalog.Roles[access.SuperRole].Permissions) {
			return nil, d.Fail("DEPENDENCY_UNAVAILABLE")
		}
	} else if err := v.policy.Catalog.ValidateRole(codes); err != nil {
		return nil, err
	}
	var bindings []d.Binding
	var read d.Binding
	for _, code := range codes {
		p := v.policy.Catalog.Permissions[code]
		if !slices.Contains(p.SubjectKinds, sub.Kind) || p.RiskLevel == access.RiskProtected && !protected {
			return nil, d.Fail("PROTECTED_OPERATION")
		}
		b := d.Binding{PermissionCode: code, Generation: role.Associations[code], Mode: d.Global, Groups: []d.Group{}}
		if p.ScopeRequired {
			i, ok := indices[b.Generation]
			if !ok {
				return nil, d.Invalid("draft.scopes")
			}
			b.Mode = d.Scoped
			b.Groups = input.Scopes[i].Groups
			normalized, e := v.policy.Catalog.NormalizeBinding(b)
			if e != nil {
				var detail *d.Error
				if errors.As(e, &detail) {
					return nil, &d.Error{Reason: detail.Reason, Field: fmt.Sprintf("draft.scopes[%d].%s", i, detail.Field)}
				}
				return nil, e
			}
			b = normalized
			delete(indices, b.Generation)
		}
		if code == access.UserRead {
			read = b
		}
		bindings = append(bindings, b)
	}
	if len(indices) > 0 || role.Associations[access.UserCreate] != "" && !d.HasCreateRead(read) {
		return nil, d.Invalid("draft.scopes")
	}
	byCode := map[string]d.Binding{}
	for _, b := range bindings {
		byCode[b.PermissionCode] = b
	}
	issues := v.bindingIssues(sub, "strict", role.Associations, byCode)
	for _, b := range bindings {
		if field, ok := issues[b.PermissionCode]; ok {
			return nil, d.Invalid(fmt.Sprintf("draft.scopes[%d].%s", paths[b.Generation], field))
		}
	}
	if e := v.prepare([]d.GrantRecord{{Bindings: bindings}}); e != nil {
		return nil, e
	}
	for _, b := range bindings {
		for j, group := range b.Groups {
			for k, cond := range group.Conditions {
				if v.policy.Catalog.Scopes[cond.ScopeCode].ManagedOnly && !role.SystemManaged || cond.ScopeCode == access.AllAccounts && !protected {
					return nil, d.Fail("PROTECTED_OPERATION")
				}
				if _, _, e := v.validate(actor, sub, cond, true); e != nil {
					var detail *d.Error
					if errors.As(e, &detail) && (detail.Reason == "INVALID_ARGUMENT" || detail.Reason == "SCOPE_STALE") {
						path := fmt.Sprintf("draft.scopes[%d].groups[%d].conditions[%d]", paths[b.Generation], j, k)
						if detail.Field != "" {
							path += "." + detail.Field
						}
						return nil, &d.Error{Reason: detail.Reason, Field: path}
					}
					return nil, e
				}
			}
		}
	}
	return bindings, nil
}
func subValidForRole(role d.Role, input d.Draft) bool {
	return role.Status == d.RoleEnabled && len(role.Associations) > 0 && input.RoleID == role.ID
}

// Initial issuance and the offline handover share the same checked path.
// A caller of the online grant API cannot choose a managed role.
func (v *view) issueManaged(u d.User, actor string, at time.Time) (d.GrantRecord, error) {
	return v.issueTemplate(u, actor, at, access.SuperRole)
}

func (v *view) issueTemplate(u d.User, actor string, at time.Time, code string) (d.GrantRecord, error) {
	var record d.GrantRecord
	def, ok := v.policy.Catalog.Roles[code]
	if !ok {
		return record, d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	if def.SystemManaged && !u.Ready() {
		return record, d.Fail("INVALID_USER_STATE")
	}
	roles, _, err := v.tx.Roles(out.RoleQuery{Code: code, At: v.state.At, Page: out.Page{Limit: 1}})
	if err != nil {
		return record, err
	}
	if len(roles) != 1 || roles[0].Code != code || roles[0].Status != d.RoleEnabled ||
		roles[0].SystemManaged != def.SystemManaged || !slices.Equal(slices.Sorted(maps.Keys(roles[0].Associations)), def.Permissions) {
		return record, d.Fail("DEPENDENCY_UNAVAILABLE")
	}
	role := roles[0]
	draft := d.Draft{RoleID: role.ID, ExpectedRoleVersion: role.Version}
	for _, key := range def.Permissions {
		p := v.policy.Catalog.Permissions[key]
		if !p.ScopeRequired {
			continue
		}
		if !role.SystemManaged || len(p.FullScope) == 0 {
			return record, d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		var group d.Group
		for _, scope := range p.FullScope {
			group.Conditions = append(group.Conditions, d.Condition{ScopeCode: scope, ScopeVersion: v.policy.Catalog.Scopes[scope].Version, Parameters: d.Parameters{None: &struct{}{}}})
		}
		draft.Scopes = append(draft.Scopes, d.GrantScope{RolePermissionID: role.Associations[key], Groups: []d.Group{group}})
	}
	bindings, err := v.draft(role, d.UserSubject(actor), d.UserSubject(u.ID), draft, true)
	if err != nil {
		return record, err
	}
	remark := "开户初始绑定"
	if role.SystemManaged {
		remark = "系统托管，随权限目录自动同步"
	}
	record = d.GrantRecord{ID: newID(), Role: role.RoleRef, Subject: summary(u), Status: d.Active, Version: 1, CreatedAt: at, UpdatedAt: at,
		ValidFrom: at, CreatedBy: actor, Bindings: bindings, AcceptedRoleVersion: role.Version, CurrentRoleVersion: role.Version,
		Current: role.Associations, Introduced: role.Introduced, Remark: remark}
	return record, v.tx.SaveGrant(record, actor, true)
}

func (v *view) initial(u d.User, actor string, templates []access.InitialGrant, audit *out.Audit) error {
	var issued []map[string]any
	for _, template := range templates {
		record, err := v.issueTemplate(u, actor, u.CreatedAt, template.RoleCode)
		if err != nil {
			return err
		}
		if record.Role.SystemManaged {
			qualified, err := v.tx.Maintainer(u.ID)
			if err != nil {
				return err
			}
			if !qualified {
				return d.Fail("LAST_MAINTAINER")
			}
		}
		issued = append(issued, map[string]any{"grantId": record.ID, "roleId": record.Role.ID, "roleVersion": record.AcceptedRoleVersion})
	}
	audit.Summary["initialGrants"] = issued
	audit.RevisionBefore = v.state.Revision
	audit.RevisionAfter = v.state.Revision + 1
	return nil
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
	rebind := create || op == "ReplaceGrant" && q.Validity == nil
	protected := c.actor.allows(access.GrantManageProtected)
	if q.Validity != nil && (op != "ReplaceGrant" || q.Draft.RoleID != "" || q.Draft.ExpectedRoleVersion != 0 || q.Draft.Scopes != nil || q.Draft.ValidFrom != nil || q.Draft.ValidUntil != nil) {
		return d.Invalid("validity")
	}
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
		records = append(records, d.GrantRecord{ID: newID(), Status: d.Active, Version: 1, Subject: d.SubjectSummary{Subject: sub}, CreatedBy: actor, CreatedAt: at, UpdatedAt: at})
	}
	for i, item := range items {
		if ids[item.ID] || !d.ValidID(item.ID) || item.ExpectedVersion < 1 {
			return d.Invalid(fmt.Sprintf("items[%d]", i))
		}
		ids[item.ID] = true
	}
	if len(items) > 0 {
		rows, _, err := c.tx.Grants(out.GrantQuery{IDs: slices.Sorted(maps.Keys(ids)), At: at})
		if err != nil {
			return err
		}
		byID := make(map[string]d.GrantRecord, len(rows))
		for _, g := range rows {
			byID[g.ID] = g
		}
		for _, item := range items {
			g, ok := byID[item.ID]
			if !ok {
				if batch {
					return d.Fail("FORBIDDEN")
				}
				return d.Fail("TARGET_NOT_FOUND")
			}
			if g.Role.SystemManaged || g.Protected && !protected {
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
		if role.SystemManaged || role.Protected && !protected {
			return d.Fail("PROTECTED_OPERATION")
		}
		if role.Version != q.Draft.ExpectedRoleVersion {
			return d.Fail("VERSION_CONFLICT")
		}
		if !subValidForRole(role, q.Draft) {
			return d.Fail("INVALID_ROLE_STATE")
		}
		c.facts["role"] = d.Digest([]any{role.Version, role.Associations})

		c.limit(q.Draft.ValidFrom)
		c.limit(q.Draft.ValidUntil)
	}
	var users map[string]d.User
	if batch && create {
		var keys []string
		for _, subject := range subjects {
			if subject.Kind == d.UserKind {
				keys = append(keys, subject.ID)
			}
		}
		if len(keys) > 0 {
			users, e = c.tx.ReadUsers(keys...)
			if e != nil {
				return e
			}
		}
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
		if op == "ReplaceGrant" || rebind || op == "ResumeGrant" {
			if users != nil && sub.Kind == d.UserKind {
				user, ok := users[sub.ID]
				if !ok {
					return d.Fail("FORBIDDEN")
				}
				g.Subject = summary(user)
			} else {
				g.Subject, e = c.lookup(sub)
				if e != nil {
					return e
				}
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
			if !create && (rebind && g.Role.ID != role.ID || g.Status != d.Active) {
				return d.Fail("INVALID_GRANT_STATE")
			}
			start, until := q.Draft.ValidFrom, q.Draft.ValidUntil
			if q.Validity != nil {
				start, until = q.Validity.ValidFrom, q.Validity.ValidUntil
			}
			from := at
			if !create {
				from = g.ValidFrom
			}
			if start != nil {
				from = start.UTC()
			}
			c.limit(start)
			c.limit(until)
			if from.Year() < 1 || from.Nanosecond()%1000 != 0 || until != nil && (!from.Before(*until) || !at.Before(*until) || until.Nanosecond()%1000 != 0) {
				return d.Invalid("draft.validUntil")
			}
			if until == nil {
				noExpiry = true
			}
			bindings := g.Bindings
			if rebind {
				var err error
				bindings, err = c.draft(role, d.UserSubject(actor), sub, q.Draft, protected)
				if err != nil {
					return err
				}
				g.Role = role.RoleRef
				g.RoleStatus = role.Status
				g.Current = role.Associations
				g.Introduced = role.Introduced
				g.AcceptedRoleVersion = role.Version
				g.CurrentRoleVersion = role.Version
				g.Protected = role.Protected
			}
			if !create && g.ValidFrom.Equal(from) && sameTime(g.ValidUntil, until) && d.Overlap(g.Bindings, bindings) {
				return d.Invalid("draft")
			}
			g.Bindings = bindings
			g.ValidFrom = from
			g.ValidUntil = until
			if rebind {
				g.Remark = safeReason(c.req.Reason)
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
			draft := d.Draft{RoleID: g.Role.ID}
			for _, b := range g.Bindings {
				if b.Mode == d.Scoped {
					draft.Scopes = append(draft.Scopes, d.GrantScope{RolePermissionID: b.Generation, Groups: b.Groups})
				}
			}
			if _, err = c.draft(role, d.UserSubject(actor), sub, draft, protected); err != nil {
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
	if create || op == "ReplaceGrant" {
		duplicate, err := c.tx.Duplicate(records)
		if err != nil {
			return err
		}
		if duplicate {
			return d.Fail("DUPLICATE_GRANT")
		}
	}
	diffs, e := c.grantImpact(before, records)
	if e != nil {
		return e
	}
	if noExpiry {
		c.impact.Warnings = append(c.impact.Warnings, "长期授权，无自动截止时间")
	}
	if len(records) > 0 && records[0].Status == d.Active && at.Before(records[0].ValidFrom) {
		c.impact.Warnings = append(c.impact.Warnings, "计划生效时间为 "+grantTime(records[0].ValidFrom)+"，在此之前不增加可用权限")
	}
	if batch {
		c.impact.Warnings = append(c.impact.Warnings, "整批同时生效，任一项失败则全部回滚")
	}
	for _, code := range c.impact.Added {
		p := c.policy.Catalog.Permissions[code]
		if len(p.Dependencies) > 0 || len(p.ConditionalDependencies) > 0 {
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
		audit.Summary["roleVersion"] = g.CurrentRoleVersion
		audit.Summary["previousRoleVersion"] = before[i].AcceptedRoleVersion
		audit.Summary["acceptedRoleVersion"] = g.AcceptedRoleVersion
		var generations []string
		for _, b := range g.Bindings {
			generations = append(generations, b.Generation)
		}
		audit.Summary["associationIds"] = generations
		audit.Summary["added"] = diffs[i].added
		audit.Summary["effectiveAdded"] = diffs[i].effectiveAdded
		audit.Summary["effectiveRemoved"] = diffs[i].effectiveRemoved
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
	// A change can make a selected account sensitive within this transaction.
	c.validIDs, c.checked = nil, nil
	if e = c.prepare(records); e != nil {
		return e
	}
	for i := range records {
		if _, e = c.evaluate(&records[i]); e != nil {
			return e
		}
		records[i].AllowedActions = c.grantActions(records[i])
	}
	if batch {
		r.Grants = records
	} else {
		r.Grant = &records[0]
	}
	return nil
}
func (c *change) factsFor(sub d.Subject) (map[string]string, error) { return c.view.facts(sub) }
