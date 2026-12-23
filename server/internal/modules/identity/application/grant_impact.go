package application

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"stone-links/server/internal/access"
	d "stone-links/server/internal/modules/identity/domain"
	out "stone-links/server/internal/modules/identity/port/outbound"
)

// A grant edit changes bindings, time or both. Keep one delta per record so
// a batch cannot attribute a sibling's permissions to the wrong audit event.
type grantDelta struct {
	added, removed, changed []string
}

func activeBindings(g d.GrantRecord) map[string]d.Binding {
	result := make(map[string]d.Binding)
	if g.Status != d.Active {
		return result
	}
	for _, b := range g.Bindings {
		if b.Generation != "" && b.Generation == g.Current[b.PermissionCode] {
			result[b.PermissionCode] = b
		}
	}
	return result
}

func grantDifference(old, next d.GrantRecord) grantDelta {
	before, after := activeBindings(old), activeBindings(next)
	diff := grantDelta{added: []string{}, removed: []string{}, changed: []string{}}
	for code, b := range after {
		previous, ok := before[code]
		switch {
		case !ok:
			diff.added = append(diff.added, code)
		case d.Digest(previous) != d.Digest(b):
			diff.changed = append(diff.changed, code)
		}
	}
	for code := range before {
		if _, ok := after[code]; !ok {
			diff.removed = append(diff.removed, code)
		}
	}
	slices.Sort(diff.added)
	slices.Sort(diff.removed)
	slices.Sort(diff.changed)
	return diff
}

func period(g d.GrantRecord) string {
	until := "长期"
	if g.ValidUntil != nil {
		until = g.ValidUntil.UTC().Format(time.RFC3339Nano)
	}
	return g.ValidFrom.UTC().Format(time.RFC3339Nano) + " 至 " + until
}

func scopeCounts(bindings []d.Binding) map[string]int {
	counts := map[string]int{}
	for _, b := range bindings {
		for _, group := range b.Groups {
			for _, condition := range group.Conditions {
				counts[fmt.Sprintf("%s@%d", condition.ScopeCode, condition.ScopeVersion)]++
			}
		}
	}
	return counts
}

// Only an exact, finite user selection supports a statement about individual
// targets. Dynamic ownership and third-party scopes require their own matcher.
func fixedUserTargets(branch d.Branch) (map[string]bool, bool) {
	var targets map[string]bool
	for _, binding := range branch.Required {
		if binding.Mode == d.Global {
			continue
		}
		values := map[string]bool{}
		all := false
		for _, group := range binding.Groups {
			var selected []string
			for _, cond := range group.Conditions {
				switch cond.ScopeCode {
				case access.AllUsers:
				case access.SelectedUsers:
					if cond.Parameters.IdentifierList == nil {
						return nil, false
					}
					selected = cond.Parameters.IdentifierList.Values
				default:
					return nil, false
				}
			}
			if selected == nil {
				all = true
				break
			}
			for _, id := range selected {
				values[id] = true
			}
		}
		if all {
			continue
		}
		if targets == nil {
			targets = values
			continue
		}
		for id := range targets {
			if !values[id] {
				delete(targets, id)
			}
		}
	}
	return targets, len(branch.Required) > 0
}

func describeScopeEdit(before, after d.Binding) string {
	old, oldKnown := fixedUserTargets(d.Branch{Required: []d.Binding{before}})
	next, nextKnown := fixedUserTargets(d.Branch{Required: []d.Binding{after}})
	if oldKnown && nextKnown && old != nil && next != nil {
		common := 0
		for id := range old {
			if next[id] {
				common++
			}
		}
		return fmt.Sprintf("指定用户增加 %d 个、移除 %d 个，实际访问仍受操作依赖限制", len(next)-common, len(old)-common)
	}
	return fmt.Sprintf("条件组 %d 组 → %d 组，操作保留，目标按新条件重新判断", len(before.Groups), len(after.Groups))
}
func scopeRelation(reference, other d.Branch) string {
	if ids, known := fixedUserTargets(reference); known && len(ids) > 0 {
		if available, ok := fixedUserTargets(other); ok {
			common := 0
			for id := range ids {
				if available == nil || available[id] {
					common++
				}
			}
			switch common {
			case 0:
				return "范围不同，不覆盖本次指定目标"
			case len(ids):
				return fmt.Sprintf("覆盖本次全部 %d 个指定目标", len(ids))
			default:
				return fmt.Sprintf("范围部分重叠，覆盖本次 %d 个指定目标中的 %d 个", len(ids), common)
			}
		}
	}
	if len(reference.Required) > 0 && d.Digest(reference.Required) == d.Digest(other.Required) {
		return "范围条件相同，目标仍须满足业务限制"
	}
	return "范围单独判定，具体目标须按各自条件核验"
}

type sourceCheck struct {
	record d.GrantRecord
	codes  []string
}

// Query user grants once per change, including all subjects of a batch.
// External IDs are namespaced and may not be treated as user UUIDs.
func (c *change) remainingSources(checks []sourceCheck) error {
	if len(checks) == 0 {
		return nil
	}
	excluded := map[string]bool{}
	bySubject := map[d.Subject][]int{}
	var userIDs []string
	var candidates []d.GrantRecord
	read := func(q out.GrantQuery) error {
		q.Current = true
		q.At = c.state.At
		rows, _, err := c.tx.Grants(q)
		if err == nil {
			candidates = append(candidates, rows...)
		}
		return err
	}
	for i, check := range checks {
		excluded[check.record.ID] = true
		sub := check.record.Subject.Subject
		if _, seen := bySubject[sub]; !seen {
			if sub.Kind == d.UserKind {
				userIDs = append(userIDs, sub.ID)
			} else if err := read(out.GrantQuery{Subject: sub}); err != nil {
				return err
			}
		}
		bySubject[sub] = append(bySubject[sub], i)
	}
	if len(userIDs) > 0 {
		if err := read(out.GrantQuery{UserIDs: userIDs}); err != nil {
			return err
		}
	}
	candidates = slices.DeleteFunc(candidates, func(g d.GrantRecord) bool {
		return excluded[g.ID] || g.RoleStatus != d.RoleEnabled || g.Subject.Kind == d.UserKind && !g.Subject.Available
	})
	if len(candidates) > 0 {
		rows := slices.Clone(candidates)
		for _, check := range checks {
			rows = append(rows, check.record)
		}
		if err := c.prepare(rows); err != nil {
			return err
		}
	}
	seen := make([]map[string]bool, len(checks))
	label := func(index int) string {
		if c.req.Operation == "DisableRole" || c.req.Operation == "SetRolePermissions" {
			return " · 对应原授权 " + checks[index].record.ID
		}
		if len(checks) > 1 {
			return fmt.Sprintf(" · 本批第 %d 项", index+1)
		}
		return ""
	}
	for i := range seen {
		seen[i] = map[string]bool{}
	}
	facts := map[d.Subject]map[string]bool{}
	references := map[int]map[string]d.Branch{}
	var warnings []string
	for i := range candidates {
		g := &candidates[i]
		sub := g.Subject.Subject
		c.limit(&g.ValidFrom)
		c.limit(g.ValidUntil)
		if c.state.At.Before(g.ValidFrom) {
			continue
		}
		plans, err := c.evaluate(g)
		if err != nil {
			return err
		}
		for _, index := range bySubject[sub] {
			check := checks[index]
			for _, code := range check.codes {
				branch, active := plans[code]
				protected := g.Kind == d.AdminGrant && c.policy.Catalog.Roles[access.AdminRole].Allows(code)
				if !active && !protected {
					continue
				}
				if references[index] == nil {
					ref, err := c.evaluate(&check.record)
					if err != nil {
						return err
					}
					references[index] = ref
				}
				relation := scopeRelation(references[index][code], branch)
				if protected {
					relation = "平台管理员资格，仍受账号安全限制"
				}
				item := label(index)
				seen[index][code] = true
				module := c.policy.Catalog.Permissions[code].Module
				if module != "" && module != "identity" && !facts[sub][module] {
					stamp, e := c.moduleFacts(sub, module)
					if e != nil {
						return e
					}
					if facts[sub] == nil {
						facts[sub] = map[string]bool{}
					}
					facts[sub][module] = true
					c.facts["effective/"+d.Digest(sub)+"/"+module] = d.Digest(stamp)
				}
				warnings = append(warnings, fmt.Sprintf("其他有效来源 · %s · 授权 %s · %s%s", code, g.ID, relation, item))
				c.facts["source/"+g.ID+"/"+code] = d.Digest([]any{g.Version, g.Subject.AuthVersion, g.ValidFrom, g.ValidUntil, branch.Required})
			}
		}
	}
	switch c.req.Operation {
	case "RevokeGrant", "BatchRevokeGrants", "SuspendGrant", "SetRolePermissions", "DisableRole":
		for i, check := range checks {
			for _, code := range check.codes {
				if !seen[i][code] {
					warnings = append(warnings, "无其他有效来源 · "+code+label(i))
				}
			}
		}
	}
	slices.Sort(warnings)
	c.impact.Warnings = append(c.impact.Warnings, warnings...)
	return nil
}

func (c *change) grantImpact(before, after []d.GrantRecord) ([]grantDelta, error) {
	diffs := make([]grantDelta, len(after))
	var checks []sourceCheck
	added, removed := map[string]bool{}, map[string]bool{}
	for i, g := range after {
		old := before[i]
		diff := grantDifference(old, g)
		diffs[i] = diff
		for _, code := range diff.added {
			added[code] = true
		}
		for _, code := range diff.removed {
			removed[code] = true
		}
		check := sourceCheck{record: old, codes: diff.removed}
		if len(diff.added) > 0 && len(diff.removed) == 0 {
			check = sourceCheck{record: g, codes: diff.added}
		}
		if c.req.Operation == "ReplaceGrant" {
			if !old.ValidFrom.Equal(g.ValidFrom) || !sameTime(old.ValidUntil, g.ValidUntil) {
				c.impact.Warnings = append(c.impact.Warnings, "有效期变更 · "+period(old)+" → "+period(g))
			}
			if len(diff.changed) > 0 {
				oldBindings, newBindings := activeBindings(old), activeBindings(g)
				for _, code := range diff.changed {
					c.impact.Warnings = append(c.impact.Warnings, "范围变更 · "+code+" · "+describeScopeEdit(oldBindings[code], newBindings[code]))
				}
			}
			check = sourceCheck{record: old, codes: append(slices.Sorted(maps.Keys(activeBindings(old))), diff.added...)}
		}
		checks = append(checks, check)
	}
	c.impact.Added = slices.Sorted(maps.Keys(added))
	c.impact.Removed = slices.Sorted(maps.Keys(removed))
	if err := c.remainingSources(checks); err != nil {
		return nil, err
	}
	return diffs, nil
}
