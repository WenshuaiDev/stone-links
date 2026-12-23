package application

import (
	"maps"
	"math"
	"slices"
	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	out "stone-links/server/internal/modules/identity/port/outbound"
	"strings"
	"time"
	"unicode/utf8"
)

func (v *view) findRole(id string) (d.Role, error) {
	if !d.ValidID(id) {
		return d.Role{}, d.Invalid("id")
	}
	roles, _, e := v.tx.Roles(out.RoleQuery{ID: id, Page: out.Page{Limit: 1}, At: v.state.At})
	if e != nil {
		return d.Role{}, e
	}
	if len(roles) != 1 {
		return d.Role{}, d.Fail("TARGET_NOT_FOUND")
	}
	if err := v.countEffective(roles); err != nil {
		return d.Role{}, err
	}
	return roles[0], nil
}
func (c *change) role(r *in.Response) error {
	req := c.req
	op := req.Operation
	if op == "ListRoles" {
		var err error
		r.Roles, r.Total, err = c.tx.Roles(out.RoleQuery{Page: page(req), At: c.state.At, Type: req.Type, Status: req.Status})
		if err != nil {
			return err
		}
		return c.countEffective(r.Roles)
	}
	a := c.m.Principal.User.ID
	var role d.Role
	var err error
	if op != "CreateRole" {
		role, err = c.findRole(req.ID)
		if err != nil {
			return err
		}
		if op == "GetRole" || op == "GetRolePermissions" {
			r.Role = &role
			if op == "GetRolePermissions" {
				for _, code := range slices.Sorted(maps.Keys(role.Associations)) {
					r.Permissions = append(r.Permissions, c.policy.Catalog.Permissions[code])
				}
				r.RetiredCodes = role.Retired
			}
			return nil
		}
		if role.Type == d.Builtin {
			return d.Fail("PROTECTED_OPERATION")
		}
		if confirmable(op) {
			own, err := c.tx.OwnsRole(a, role.ID, c.state.At)
			if err != nil {
				return err
			}
			if own {
				return d.Fail("SELF_OPERATION_FORBIDDEN")
			}
		}
		if req.ExpectedVersion < 1 {
			return d.Invalid("expectedVersion")
		}
		if role.Version != req.ExpectedVersion {
			return d.Fail("VERSION_CONFLICT")
		}
		if role.Version == math.MaxInt64 && op != "CopyRole" {
			return d.Fail("VERSION_EXHAUSTED")
		}
	}
	if confirmable(op) {
		if err = c.bind(); err != nil {
			return err
		}
	}
	var added, removed []string
	before := role
	if op == "CreateRole" || op == "CopyRole" {
		if req.Name == nil {
			return d.Invalid("name")
		}
		role.ID = newID()
		role.Code = "custom." + strings.ReplaceAll(role.ID, "-", "")
		role.Type = d.Custom
		role.Status = d.RoleEnabled
		role.CreatedAt = c.state.At
		role.Version = 1
		if op == "CopyRole" {
			if len(before.Retired) > 0 {
				return d.Fail("SCOPE_STALE")
			}
			added = slices.Sorted(maps.Keys(before.Associations))
			if err = c.policy.Catalog.ValidateRole(added); err != nil {
				return err
			}
			role.Status = d.RoleDisabled
		}
	} else {
		role.Version++
	}
	role.UpdatedAt = c.state.At
	if req.Name != nil {
		if !d.ValidText(*req.Name) {
			return d.Invalid("name")
		}
		name := c.store.NormalizeRoleName(strings.Join(strings.Fields(*req.Name), " "))
		if _, err = d.DisplayName(name); err != nil {
			return d.Invalid("name")
		}
		role.Name = name
	}
	if req.Description != nil {
		if !d.ValidText(*req.Description) || utf8.RuneCountInString(*req.Description) > 256 {
			return d.Invalid("description")
		}
		role.Description = *req.Description
	}
	codes := slices.Sorted(maps.Keys(before.Associations))
	var sourceChecks []sourceCheck
	collectLosses := func(g d.GrantRecord) {
		var lost []string
		for code := range activeBindings(g) {
			if slices.Contains(c.impact.Removed, code) {
				lost = append(lost, code)
			}
		}
		if len(lost) > 0 {
			sourceChecks = append(sourceChecks, sourceCheck{record: g, codes: lost})
		}
	}
	switch op {
	case "UpdateRole":
		if role.Name == before.Name && role.Description == before.Description {
			return d.Invalid("name")
		}
	case "SetRolePermissions":
		if err = c.policy.Catalog.ValidateRole(req.PermissionCodes); err != nil {
			return err
		}
		for _, code := range req.PermissionCodes {
			if before.Associations[code] == "" {
				added = append(added, code)
			}
		}
		for _, code := range codes {
			if !slices.Contains(req.PermissionCodes, code) {
				removed = append(removed, code)
			}
		}
		if len(added)+len(removed) == 0 {
			return d.Invalid("permissionCodes")
		}
		c.impact.Added = added
		c.impact.Removed = removed
		c.impact.AffectedSubjects = role.SubjectCount
		c.impact.AffectedGrants = role.GrantCount
		if role.EffectiveGrantCount > 0 && len(removed) > 0 {
			boundary, e := c.effective(out.GrantQuery{RoleID: role.ID}, false, collectLosses)
			if e != nil {
				return e
			}
			c.limit(boundary)
		}
		if role.GrantCount > 0 && len(added) > 0 {
			c.impact.RequiresRebind = added
			c.impact.Warnings = append(c.impact.Warnings, "新增操作须逐条补配，现有授权不会自动扩大")
		}
	case "EnableRole", "DisableRole":
		if (op == "EnableRole") != (role.Status == d.RoleDisabled) {
			return d.Fail("INVALID_ROLE_STATE")
		}
		if op == "EnableRole" {
			if err = c.policy.Catalog.ValidateRole(codes); err != nil {
				return err
			}
			role.Status = d.RoleEnabled
			c.impact.Added = codes
		} else {
			role.Status = d.RoleDisabled
			c.impact.Removed = codes
		}
		subjects := map[d.Subject]bool{}
		var boundary *time.Time
		boundary, err = c.effective(out.GrantQuery{RoleID: role.ID}, true, func(g d.GrantRecord) {
			c.impact.AffectedGrants++
			subjects[g.Subject.Subject] = true
			if op == "DisableRole" {
				collectLosses(g)
			}
		})
		c.impact.AffectedSubjects = int64(len(subjects))
		c.limit(boundary)
		if err != nil {
			return err
		}
	case "DeleteRole":
		if role.Status != d.RoleDisabled {
			return d.Fail("INVALID_ROLE_STATE")
		}
		used, e := c.tx.RoleReferenced(role.ID)
		if e != nil {
			return e
		}
		if used {
			return d.Fail("ROLE_IN_USE")
		}
		role.Status = "ROLE_STATUS_DELETED"
		c.impact.Removed = codes
	}
	effect := confirmable(op)
	if effect {
		if err := c.remainingSources(sourceChecks); err != nil {
			return err
		}
		c.facts["associations"] = d.Digest(before.Associations)
		if err = c.confirm(); err != nil || c.preview {
			return err
		}
	}
	if err = c.tx.SaveRole(role, a, added, removed); err != nil {
		return err
	}
	if effect {
		if err = c.tx.Advance(); err != nil {
			return err
		}
	}
	audit := c.event(role.ID, "ROLE", role.Version, effect)
	audit.RoleID = role.ID
	audit.Summary["roleName"] = safeReason(role.Name)
	if op == "UpdateRole" {
		audit.Summary["previousRoleName"] = safeReason(before.Name)
	}
	audit.Summary["status"] = role.Status
	if op == "CopyRole" {
		audit.Summary["sourceRoleId"] = before.ID
	}
	if err = c.tx.Append(c.ctx, audit); err != nil {
		return err
	}
	if op == "DeleteRole" {
		r.DeletedID = role.ID
		r.Version = role.Version
		return nil
	}
	after, err := c.findRole(role.ID)
	if err != nil {
		return err
	}
	r.Role = &after
	if op == "SetRolePermissions" {
		for _, code := range slices.Sorted(maps.Keys(after.Associations)) {
			r.Permissions = append(r.Permissions, c.policy.Catalog.Permissions[code])
		}
	}
	return nil
}
