// Package scope implements the device module's scope provider. SQL selection,
// operation checks and authorization previews all consume complete branches.
package scope

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	a "stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func unavailable() error         { return &in.Error{Reason: "DEPENDENCY_UNAVAILABLE"} }
func invalid(field string) error { return &in.Error{Reason: "INVALID_ARGUMENT", Field: field} }

func IDs(p in.Plan, code string) []string {
	ids := map[string]bool{}
	for _, branch := range p.Branches {
		for _, b := range branch.Required {
			for _, g := range b.Groups {
				for _, c := range g.Conditions {
					if c.ScopeCode == code && c.Parameters.IdentifierList != nil {
						for _, id := range c.Parameters.IdentifierList.Values {
							ids[id] = true
						}
					}
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(ids))
}

// AllTargets is used for the target selector only. A particular device must
// still match every dependency and its paired device scope in one branch.
func AllTargets(p in.Plan) bool {
	if p.PermissionCode != a.MembershipManage {
		return false
	}
	for _, branch := range p.Branches {
		for _, binding := range branch.Required {
			if binding.PermissionCode != a.MembershipManage {
				continue
			}
			for _, group := range binding.Groups {
				for _, c := range group.Conditions {
					if c.ScopeCode == a.AllTargetGroups && c.Parameters.None != nil {
						return true
					}
				}
			}
		}
	}
	return false
}

func CanTarget(p in.Plan, id string) bool {
	return uuidOK(id) && (AllTargets(p) || slices.Contains(IDs(p, a.TargetGroups), id))
}

// Caller supplies the unqualified table alias and the next PostgreSQL
// placeholder number. The business query also filters out deleted rows.
func Predicate(p in.Plan, alias string, start int) (string, []any, error) {
	return predicate(p, alias, start, "", false)
}
func TransferPredicate(p in.Plan, alias string, start int, groupID string, joining bool) (string, []any, error) {
	if p.PermissionCode != a.MembershipManage || !uuidOK(groupID) {
		return "", nil, invalid("groupId")
	}
	return predicate(p, alias, start, groupID, joining)
}
func join(op string) func([]string) string {
	return func(parts []string) string { return "(" + strings.Join(parts, op) + ")" }
}
func predicate(p in.Plan, alias string, start int, groupID string, joining bool) (string, []any, error) {
	if len(p.Branches) == 0 {
		return "FALSE", nil, nil
	}
	if start < 1 || alias == "" || strings.Trim(alias, "abcdefghijklmnopqrstuvwxyz_0123456789") != "" {
		return "", nil, unavailable()
	}
	var args []any
	param := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(start+len(args)-1) }
	expr, err := in.Filter(p, func(c in.Condition) (string, error) {
		switch c.ScopeCode {
		case a.AllDevices, a.AllGroups:
			return "TRUE", nil
		case a.AllTargetGroups:
			if p.PermissionCode != a.MembershipManage || !uuidOK(groupID) || c.Parameters.None == nil {
				return "", unavailable()
			}
			return "TRUE", nil
		case a.CreatedDevices:
			return alias + ".created_by=" + param(p.Subject.ID) + "::uuid", nil
		}
		if c.Parameters.IdentifierList == nil {
			return "", unavailable()
		}
		ids := c.Parameters.IdentifierList.Values
		switch c.ScopeCode {
		case a.SelectedDevices, a.SelectedGroups:
			return alias + ".id=ANY(" + param(ids) + "::uuid[])", nil
		case a.DevicesByGroup:
			// Joining can only add an I4 match. Leaving can only remove it.
			// The smaller set is the intersection of old and proposed memberships.
			if groupID != "" && !joining {
				ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == groupID })
				if len(ids) == 0 {
					return "FALSE", nil
				}
			}
			return "EXISTS (SELECT 1 FROM device_group_members sm WHERE sm.device_id=" + alias + ".id AND sm.group_id=ANY(" + param(ids) + "::uuid[]))", nil
		case a.TargetGroups:
			if groupID == "" {
				return "", unavailable()
			}
			if slices.Contains(ids, groupID) {
				return "TRUE", nil
			}
			return "FALSE", nil
		}
		return "", unavailable()
	}, join(" AND "), join(" OR "))
	return expr, args, err
}

type target struct {
	subject, id, creator, group string
	members                     []string
}

func (t target) matches(c in.Condition) bool {
	switch c.ScopeCode {
	case a.AllDevices, a.AllGroups:
		return true
	case a.AllTargetGroups:
		return c.Parameters.None != nil && uuidOK(t.group)
	case a.CreatedDevices:
		return t.creator != "" && t.creator == t.subject
	}
	if c.Parameters.IdentifierList == nil {
		return false
	}
	ids := c.Parameters.IdentifierList.Values
	switch c.ScopeCode {
	case a.SelectedDevices, a.SelectedGroups:
		return slices.Contains(ids, t.id)
	case a.DevicesByGroup:
		return slices.ContainsFunc(t.members, func(g string) bool { return slices.Contains(ids, g) })
	case a.TargetGroups:
		return t.group != "" && slices.Contains(ids, t.group)
	}
	return false
}
func (t target) allows(p in.Plan) bool {
	matched, err := in.Filter(p, func(c in.Condition) (bool, error) { return t.matches(c), nil },
		func(v []bool) bool { return !slices.Contains(v, false) }, func(v []bool) bool { return slices.Contains(v, true) })
	return err == nil && matched
}
func Matches(p in.Plan, id, createdBy string, groups []string) bool {
	return (target{subject: p.Subject.ID, id: id, creator: createdBy, members: groups}).allows(p)
}

// Transfer checks both ends in the same grant, preserving the group-to-device
// pairing. The self-reference guard and lifecycle test are separate.
func Transfer(p in.Plan, id, createdBy string, groups []string, groupID string, joining bool) bool {
	if p.PermissionCode != a.MembershipManage || groupID == "" {
		return false
	}
	old := target{p.Subject.ID, id, createdBy, groupID, groups}
	next := old
	if joining {
		next.members = append(slices.Clone(groups), groupID)
	} else {
		next.members = slices.DeleteFunc(slices.Clone(groups), func(id string) bool { return id == groupID })
	}
	for _, branch := range p.Branches {
		one := p
		one.Branches = []in.Branch{branch}
		if old.allows(one) && next.allows(one) {
			return true
		}
	}
	return false
}

// Sources identifies the exact grant, association generation and matching
// conjunctions, including dependencies. One fingerprint per matched group
// preserves an existing result when another group becomes applicable.
func Sources(p in.Plan, id, createdBy string, groups []string) []string {
	t := target{subject: p.Subject.ID, id: id, creator: createdBy, members: groups}
	var out []string
	for _, branch := range p.Branches {
		one := p
		one.Branches = []in.Branch{branch}
		global := len(branch.Required) > 0 && branch.Required[0].PermissionCode == p.PermissionCode &&
			!slices.ContainsFunc(branch.Required, func(r in.Binding) bool { return r.Mode != in.Global || len(r.Groups) > 0 })
		if !global && !t.allows(one) {
			continue
		}
		for _, binding := range branch.Required {
			record := func(group in.Group) {
				raw, _ := json.Marshal([]any{p.Subject, p.PermissionCode, branch.GrantID, branch.GrantVersion, branch.Role.ID, branch.RoleVersion, branch.From, branch.Until, binding.PermissionCode, binding.Generation, group.ID, group.Conditions})
				out = append(out, fmt.Sprintf("%x", sha256.Sum256(raw)))
			}
			if binding.Mode == in.Global && len(binding.Groups) == 0 {
				record(in.Group{})
			}
			for _, group := range binding.Groups {
				if len(group.Conditions) > 0 && !slices.ContainsFunc(group.Conditions, func(c in.Condition) bool { return !t.matches(c) }) {
					record(group)
				}
			}
		}
	}
	slices.Sort(out)
	return out
}
