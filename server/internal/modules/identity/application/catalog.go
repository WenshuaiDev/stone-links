package application

import (
	"cmp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

func keyword(text, term string) bool {
	return strings.Contains(strings.ToLower(text), strings.ToLower(term))
}
func (c *change) directory(r *in.Response) error {
	q := c.req
	catalog := c.policy.Catalog
	if q.Operation == "ListPermissions" {
		var all []access.Permission
		for _, p := range catalog.Permissions {
			if q.Kind != "" && !slices.Contains(p.SubjectKinds, q.Kind) || q.Module != "" && q.Module != p.Module || q.ScopeDomain != "" && q.ScopeDomain != p.ScopeDomain || !keyword(p.Name+" "+p.Code+" "+p.Description, q.Keyword) {
				continue
			}
			all = append(all, p)
		}
		slices.SortFunc(all, func(a, b access.Permission) int {
			return cmp.Or(cmp.Compare(a.SortOrder, b.SortOrder), strings.Compare(a.Code, b.Code))
		})
		rows := pageOf(all, q, r)
		if q.Intent != "" {
			var candidates []in.SimulationCandidate
			for _, p := range rows {
				candidates = append(candidates, in.SimulationCandidate{Code: p.Code, TargetDomain: p.TargetDomain, Name: p.Name, ScopeDomain: p.ScopeDomain, InspectionMode: p.InspectionMode, ContextFields: p.ContextFields, ScopeRequired: p.ScopeRequired})
			}
			r.Candidates = candidates
		} else {
			for _, p := range rows {
				r.Permissions = append(r.Permissions, in.RolePermission{Permission: p})
			}
		}
		return nil
	}
	configuring := q.Intent == "INTENT_CREATE" || q.Intent == "INTENT_UPDATE"
	restricted := configuring && !c.actor.allows(access.GrantManageProtected)
	actor := d.UserSubject(c.m.Principal.User.ID)
	excludedUser := actor.ID
	if q.Intent == "INTENT_UPDATE" {
		original, err := c.editableGrant()
		if err != nil {
			return err
		}
		subject := original.Subject
		// A restricted user scope is relative to its recipient, just as
		// in validation and execution. The editor may be a different user.
		if subject.Kind == d.UserKind {
			excludedUser = subject.ID
		}
		if q.Operation == "ListGrantSubjects" {
			if q.Kind != subject.Kind || q.Issuer != "" && q.Issuer != subject.Issuer || q.Kind == d.ApplicationKind && q.Issuer == "" {
				return d.Invalid("kind")
			}
			var items []d.SubjectSummary
			if keyword(subject.Label, q.Keyword) {
				items = append(items, subject)
			}
			r.Subjects = pageOf(items, q, r)
			return nil
		}
		perm := catalog.Permissions[q.PermissionCode]
		if original.Current[q.PermissionCode] == "" || !perm.ScopeRequired || !slices.Contains(perm.SubjectKinds, subject.Kind) {
			return d.Fail("TARGET_NOT_FOUND")
		}
		if q.Operation == "ValidateScope" && q.Subject != subject.Subject {
			return d.Invalid("subject")
		}
	}
	if q.Operation == "ListGrantSubjects" {
		var e error
		switch q.Kind {
		case d.UserKind:
			if q.Issuer != "" && q.Issuer != "identity" {
				return d.Invalid("issuer")
			}
			r.Subjects, r.Total, e = c.tx.Subjects(page(q), actor.ID, false, !configuring)
		case d.ApplicationKind:
			provider := c.policy.Providers[q.Issuer]
			if provider == nil {
				return d.Invalid("issuer")
			}
			r.Subjects, r.Total, e = provider.Search(c.ctx, c.tx, q.Keyword, q.Page, q.PageSize)
			for _, s := range r.Subjects {
				if s.Kind != d.ApplicationKind || s.Issuer != q.Issuer || !validSubject(s.Subject) {
					return d.Fail("DEPENDENCY_UNAVAILABLE")
				}
			}
		default:
			return d.Invalid("kind")
		}
		return e
	}
	perm, ok := catalog.Permissions[q.PermissionCode]
	if !ok {
		return d.Invalid("permissionCode")
	}
	if restricted && (perm.RiskLevel == access.RiskProtected || q.Code == access.AllAccounts) {
		return d.Fail("PROTECTED_OPERATION")
	}
	if q.Operation == "ListScopeDefinitions" {
		var defs []access.ScopeDefinition
		for _, def := range catalog.Scopes {
			if def.ManagedOnly || restricted && def.Code == access.AllAccounts {
				continue
			}
			if def, allowed := perm.ScopeFor(def); allowed && keyword(def.Code+" "+def.Name+" "+def.Description, q.Keyword) {
				defs = append(defs, def)
			}
		}
		slices.SortFunc(defs, func(a, b access.ScopeDefinition) int { return strings.Compare(a.Code, b.Code) })
		r.Definitions = pageOf(defs, q, r)
		return nil
	}
	def, ok := catalog.Scopes[q.Code]
	if def.ManagedOnly {
		return d.Fail("PROTECTED_OPERATION")
	}
	if !ok || q.ScopeVersion != def.Version {
		return d.Fail("SCOPE_STALE")
	}
	if _, allowed := perm.ScopeFor(def); !allowed {
		return d.Invalid("permissionCode")
	}
	if q.Operation == "ListScopeOptions" {
		if !def.Constraints.Searchable {
			var options []access.Option
			for _, o := range def.Options {
				if keyword(o.Label+" "+o.Value, q.Keyword) {
					options = append(options, o)
				}
			}
			r.Options = pageOf(options, q, r)
			return nil
		}
		if def.Module == "identity" {
			users, n, e := c.tx.Subjects(page(q), excludedUser, true, false)
			if e != nil {
				return e
			}
			for _, u := range users {
				r.Options = append(r.Options, access.Option{Value: u.ID, Label: u.Label})
			}
			r.Total = n
			return nil
		}
		var e error
		r.Options, r.Total, e = catalog.Providers[def.Module].Options(c.ctx, c.tx, actor, q.PermissionCode, def, q.Keyword, q.Page, q.PageSize)
		if e != nil {
			return d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		return nil
	}
	if q.Subject != (d.Subject{}) {
		if !slices.Contains(perm.SubjectKinds, q.Subject.Kind) {
			return d.Fail("PROTECTED_OPERATION")
		}
		sub, e := c.lookup(q.Subject)
		if e != nil {
			return e
		}
		if !sub.Available {
			return d.Fail("SCOPE_STALE")
		}
		if sub.Subject == actor && configuring {
			return d.Fail("SELF_OPERATION_FORBIDDEN")
		}
	}
	condition := d.Condition{ScopeCode: q.Code, ScopeVersion: q.ScopeVersion, Parameters: q.Parameters}
	if q.Code == access.SelectedUsers && q.Parameters.IdentifierList != nil {
		ids := q.Parameters.IdentifierList.Values
		if len(ids) > 100 {
			return d.Invalid("parameters")
		}
		for _, id := range ids {
			if !d.ValidID(id) {
				return d.Invalid("parameters")
			}
		}
		var e error
		c.validIDs, e = c.tx.VisibleUsers(ids)
		if e != nil {
			return e
		}
	}
	normalized, _, e := c.validate(actor, q.Subject, condition, true)
	if e != nil {
		return e
	}
	r.Normalized = &normalized
	r.Description = def.Description
	if def.Module != "identity" {
		r.Description, e = catalog.Providers[def.Module].Describe(c.ctx, c.tx, normalized)
		if e != nil {
			return d.Fail("DEPENDENCY_UNAVAILABLE")
		}
	}
	if def.Dynamic {
		r.Warnings = append(r.Warnings, "范围将随权威数据的变化重新判断")
	}
	return nil
}
func (c *change) audits(r *in.Response) error {
	q := c.req
	if q.Operation == "GetAuthorizationAudit" {
		rows, _, e := c.tx.Audits(out.AuditQuery{ID: q.ID, Page: out.Page{Limit: 1}})
		if e != nil {
			return e
		}
		if len(rows) == 0 || !c.actor.allows(auditPermission(rows[0].Category)) {
			return d.Fail("TARGET_NOT_FOUND")
		}
		r.Event = &rows[0]
		return nil
	}
	if q.Category != "AUDIT_CATEGORY_AUTHORIZATION" && q.Category != "AUDIT_CATEGORY_SECURITY" {
		return d.Invalid("category")
	}
	filter := out.AuditQuery{OperationID: q.OperationID, ItemID: q.ItemID, Page: page(q), Category: q.Category, TargetType: q.TargetType, TargetID: q.TargetID, Action: q.Action, Result: q.Result, RequestID: q.RequestID, ClientRequestID: q.ClientRequestID, BatchID: q.BatchID,
		Actor: d.Subject{Kind: q.ActorKind, Issuer: q.ActorIssuer, ID: q.ActorID}, Subject: d.Subject{Kind: q.SubjectKind, Issuer: q.SubjectIssuer, ID: q.SubjectID}, From: q.From, Until: q.Until}
	for _, sub := range []d.Subject{filter.Actor, filter.Subject} {
		if sub != (d.Subject{}) && !validSubject(sub) {
			return d.Invalid("subject")
		}
	}
	if q.TargetID != "" && !d.ValidID(q.TargetID) {
		if q.TargetType == "" || !d.ValidText(q.TargetID) || utf8.RuneCountInString(q.TargetID) > 128 || slices.Contains([]string{"USER", "ROLE", "GRANT"}, q.TargetType) {
			return d.Invalid("targetId")
		}
	}
	for _, id := range []string{q.ClientRequestID, q.BatchID, q.OperationID, q.ItemID} {
		if id != "" && !d.ValidID(id) {
			return d.Invalid("id")
		}
	}
	if filter.Until == nil {
		filter.Until = &c.state.At
	}
	if filter.From == nil {
		start := filter.Until.Add(-7 * 24 * time.Hour)
		filter.From = &start
	}
	if !filter.From.Before(*filter.Until) || filter.Until.Sub(*filter.From) > 90*24*time.Hour {
		return d.Invalid("until")
	}
	var e error
	r.Events, r.Total, e = c.tx.Audits(filter)
	return e
}
