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
	added, removed, changed          []string
	effectiveAdded, effectiveRemoved []string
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

func grantTime(at time.Time) string {
	return at.In(time.FixedZone("CST", 8*3600)).Format(time.RFC3339Nano)
}

func period(g d.GrantRecord) string {
	until := "长期"
	if g.ValidUntil != nil {
		until = grantTime(*g.ValidUntil)
	}
	return grantTime(g.ValidFrom) + " 至 " + until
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
				case access.AllUsers, access.AllAccounts:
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
	delta    *grantDelta
	record   d.GrantRecord
	next     *d.GrantRecord
	addition bool
	codes    []string
}

// Omitted generations have to be removed from the candidate binding before
// resolving conditional dependents. A role can, for example, retain one
// of two possible read entrances while disabling the one a grant used.
func (c *change) expandImpact(checks []sourceCheck) {
	for i := range checks {
		check := &checks[i]
		if c.req.Operation == "SetRolePermissions" {
			next := check.record
			next.Current = maps.Clone(next.Current)
			for _, code := range c.impact.Removed {
				delete(next.Current, code)
			}
			check.next = &next
		}
		affected := map[string]bool{}
		for _, code := range check.codes {
			affected[code] = true
		}
		for n := 0; n < len(check.codes); n++ {
			parent := check.codes[n]
			for _, b := range check.record.Bindings {
				code := b.PermissionCode
				if affected[code] || b.Generation != check.record.Current[code] {
					continue
				}
				p := c.policy.Catalog.Permissions[code]
				if slices.Contains(p.Dependencies, parent) || slices.ContainsFunc(p.ConditionalDependencies, func(dep access.ConditionalDependency) bool { return dep.PermissionCode == parent }) {
					check.codes = append(check.codes, code)
					affected[code] = true
				}
			}
		}
		slices.Sort(check.codes)
	}
}

// Query user grants once per change, including all subjects of a batch.
// External IDs are namespaced and may not be treated as user UUIDs.
func (c *change) remainingSources(checks []sourceCheck) error {
	if len(checks) == 0 {
		return nil
	}
	c.expandImpact(checks)
	excluded := map[string]bool{}
	bySubject := map[d.Subject][]int{}
	var userIDs []string
	var external []d.Subject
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
			} else {
				external = append(external, sub)
			}
		}
		bySubject[sub] = append(bySubject[sub], i)
	}
	if len(external) > 0 {
		if err := read(out.GrantQuery{Subjects: external}); err != nil {
			return err
		}
	}
	if len(userIDs) > 0 {
		if err := read(out.GrantQuery{UserIDs: userIDs}); err != nil {
			return err
		}
	}
	candidates = slices.DeleteFunc(candidates, func(g d.GrantRecord) bool {
		return excluded[g.ID] || g.RoleStatus != d.RoleEnabled || g.Subject.Kind == d.UserKind && !g.Subject.Available
	})
	{
		rows := slices.Clone(candidates)
		for _, check := range checks {
			rows = append(rows, check.record)
			if check.next != nil {
				rows = append(rows, *check.next)
			}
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
	survivors := map[d.Subject]map[string][]d.Branch{}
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
		if survivors[sub] == nil {
			survivors[sub] = map[string][]d.Branch{}
		}
		for code, b := range plans {
			survivors[sub][code] = append(survivors[sub][code], b)
		}
		for _, index := range bySubject[sub] {
			check := checks[index]
			for _, code := range check.codes {
				branch, active := plans[code]
				if !active {
					continue
				}
				if references[index] == nil {
					ref, err := c.evaluate(&check.record)
					if err != nil {
						return err
					}
					if check.next != nil {
						next, e := c.evaluate(check.next)
						if e != nil {
							return e
						}
						for code, b := range next {
							if _, ok := ref[code]; !ok {
								ref[code] = b
							}
						}
					}
					references[index] = ref
				}
				relation := scopeRelation(references[index][code], branch)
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
	// Collect all dynamic set differences before querying the directory.
	// A batch and a role-wide change must not look up each grantee in turn.
	var differences []*coverageDelta
	modules := map[impactKey][]*coverageDelta{}
	var pending []out.CoverageComparison
	var results []*bool
	compare := func(subject d.Subject, code string, from, to d.Branch, dest *bool) {
		changed, query := c.losesCoverage(subject, code, from, to, survivors[subject][code])
		*dest = changed
		if query != nil {
			pending = append(pending, *query)
			results = append(results, dest)
		}
	}
	for index, check := range checks {
		subject := check.record.Subject.Subject
		previous, e := c.evaluate(&check.record)
		if e != nil {
			return e
		}
		var next map[string]d.Branch
		if check.next != nil {
			next, e = c.evaluate(check.next)
			if e != nil {
				return e
			}
		}
		if check.addition {
			previous, next = nil, previous
		}
		// A role edit retires only the removed generations. Keep plans for
		// unchanged permissions that can be restricted by reference changes.
		if c.req.Operation == "SetRolePermissions" {
			if survivors[subject] == nil {
				survivors[subject] = map[string][]d.Branch{}
			}
			for code, branch := range previous {
				if !slices.Contains(check.codes, code) {
					survivors[subject][code] = append(survivors[subject][code], branch)
				}
			}
		}
		for _, code := range check.codes {
			delta := &coverageDelta{index: index, code: code, before: previous[code], after: next[code]}
			differences = append(differences, delta)
			p := c.policy.Catalog.Permissions[code]
			if p.Module != "identity" && p.ScopeRequired {
				key := impactKey{subject, code}
				modules[key] = append(modules[key], delta)
				continue
			}
			compare(subject, code, delta.before, delta.after, &delta.lost)
			compare(subject, code, delta.after, delta.before, &delta.gained)
		}
	}
	c.combinationWarnings(checks, survivors)
	differences = append(differences, c.referenceImpact(modules, checks, survivors)...)
	if err := c.moduleImpact(modules, checks, survivors, &warnings); err != nil {
		return err
	}
	if len(pending) > 0 {
		values, err := c.tx.Uncovered(pending)
		if err != nil {
			return err
		}
		if len(values) != len(results) {
			return d.Fail("DEPENDENCY_UNAVAILABLE")
		}
		for i, v := range values {
			*results[i] = v
		}
	}
	added, removed := map[string]bool{}, map[string]bool{}
	for _, diff := range differences {
		check, code := checks[diff.index], diff.code
		if diff.lost {
			removed[code] = true
			if check.delta != nil {
				check.delta.effectiveRemoved = append(check.delta.effectiveRemoved, code)
			}
		}
		if diff.gained {
			added[code] = true
			if check.delta != nil {
				check.delta.effectiveAdded = append(check.delta.effectiveAdded, code)
			}
		}
		// The same aggregate impact can conceal a scope change for one member.
		c.facts[fmt.Sprintf("coverage/%d/%s", diff.index, code)] = d.Digest([]any{
			check.record.Subject.Subject, diff.before.Required, diff.after.Required, diff.lost, diff.gained,
		})
	}
	c.impact.EffectiveAdded = slices.Sorted(maps.Keys(added))
	c.impact.EffectiveRemoved = slices.Sorted(maps.Keys(removed))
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
		check := sourceCheck{delta: &diffs[i], record: old, next: &after[i], codes: append(slices.Clone(diff.removed), diff.added...)}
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
			check.codes = append(slices.Sorted(maps.Keys(activeBindings(old))), diff.added...)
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

// Subtract only complete branches. For finite selections, multiple remaining
// grants may jointly cover the old set, including a portion of a batch.
func (c *change) losesCoverage(subject d.Subject, code string, from, to d.Branch, others []d.Branch) (bool, *out.CoverageComparison) {
	if len(from.Required) == 0 {
		return false, nil
	}
	left, known := fixedUserTargets(from)
	same := func(a, b d.Branch) bool {
		if len(a.Required) != len(b.Required) {
			return false
		}
		for i, x := range a.Required {
			y := b.Required[i]
			if x.Mode != y.Mode || x.PermissionCode != y.PermissionCode || d.Digest(x.Groups) != d.Digest(y.Groups) {
				return false
			}
		}
		return true
	}
	remaining := slices.Clone(others)
	if len(to.Required) > 0 {
		remaining = append(remaining, to)
	}
	// Even a sole source may cover no targets. Intersect its dependencies
	// before reporting a gain or loss, including dynamic directory scopes.
	dynamic := !known
	for _, b := range remaining {
		if len(b.Required) == 0 {
			continue
		}
		if from.Required[0].Mode == d.Global || same(from, b) {
			return false, nil
		}
		if !known {
			continue
		}
		covered, ok := fixedUserTargets(b)
		if !ok {
			dynamic = true
			continue
		}
		if covered == nil {
			if left != nil || !hasCompleteDirectory(from) || hasCompleteDirectory(b) {
				return false, nil
			}
		}
		for id := range covered {
			delete(left, id)
		}
	}
	if known && left != nil && len(left) == 0 {
		return false, nil
	}
	if c.policy.Catalog.Permissions[code].ScopeDomain == access.UserDomain && (dynamic || left == nil) {
		// Use the very same predicates, sensitivity facts and dependency
		// intersections as the user list for open or ownership-based scopes.
		return false, &out.CoverageComparison{
			From:  d.Plan{Subject: subject, PermissionCode: code, Branches: []d.Branch{from}},
			Other: d.Plan{Subject: subject, PermissionCode: code, Branches: remaining},
		}
	}
	return true, nil
}
func hasCompleteDirectory(b d.Branch) bool {
	for _, r := range b.Required {
		if r.Mode == d.Scoped && !slices.ContainsFunc(r.Groups, func(g d.Group) bool { return len(g.Conditions) == 1 && g.Conditions[0].ScopeCode == access.AllAccounts }) {
			return false
		}
	}
	return true
}
