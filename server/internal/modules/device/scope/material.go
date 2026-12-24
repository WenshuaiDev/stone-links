package scope

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	a "stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func sourceCode(b in.Binding) string {
	if b.Mode != in.Scoped || len(b.Groups) != 1 || len(b.Groups[0].Conditions) != 1 {
		return ""
	}
	c := b.Groups[0].Conditions[0]
	if c.Parameters.None == nil {
		return ""
	}
	return c.ScopeCode
}

func validSourceBinding(b in.Binding, associations map[string]string, bindings map[string]in.Binding) bool {
	switch sourceCode(b) {
	case a.ModelLibrary:
		r := bindings[a.ModelRead]
		return r.Generation != "" && r.Generation == associations[a.ModelRead] && r.Mode == in.Global && len(r.Groups) == 0
	case a.ModelViaDevice:
		r := bindings[a.DeviceRead]
		return r.Generation != "" && r.Generation == associations[a.DeviceRead] && r.Mode == in.Scoped && len(r.Groups) > 0
	}
	return false
}

func equalBoundary(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Equal(*right)
}

// WithRequirement intersects a conditional operation with the extra
// prerequisite from this same authorization snapshot. Keep both generation
// IDs so a later confirmation also binds the prerequisite.
func WithRequirement(p in.Plan, code string) in.Plan {
	related := p.Related[code]
	branches := p.Branches
	p.Branches = nil
	declared := p.PermissionCode == a.TypeMove && code == a.TypeEnable ||
		p.PermissionCode == a.ModelClassify && code == a.ModelEnable ||
		p.PermissionCode == a.ChannelManage && (code == a.MetricManage || code == a.ConnectionManage) ||
		p.PermissionCode == a.MetricManage && (code == a.ChannelManage || code == a.ConnectionManage) ||
		(p.PermissionCode == a.MaterialPreview || p.PermissionCode == a.MaterialDownload) && code == a.MaterialHistory
	if !declared || related.Subject != p.Subject || related.PermissionCode != code || p.Subject.ID == "" {
		return p
	}
	byGrant := map[string]in.Branch{}
	for _, b := range related.Branches {
		if b.GrantID != "" && len(b.Required) > 0 && b.Required[0].PermissionCode == code {
			byGrant[b.GrantID] = b
		}
	}
	for _, b := range branches {
		other, ok := byGrant[b.GrantID]
		if !ok || len(b.Required) == 0 || b.Required[0].PermissionCode != p.PermissionCode ||
			other.Role.ID != b.Role.ID || other.GrantVersion != b.GrantVersion || other.RoleVersion != b.RoleVersion || !equalBoundary(other.From, b.From) || !equalBoundary(other.Until, b.Until) {
			continue
		}
		if code == a.MaterialHistory && sourceCode(b.Required[0]) != sourceCode(other.Required[0]) {
			continue
		}
		merged := slices.Clone(b.Required)
		valid := true
		for _, x := range other.Required {
			at := slices.IndexFunc(merged, func(y in.Binding) bool { return x.PermissionCode == y.PermissionCode })
			if x.Generation == "" || at >= 0 && merged[at].Generation != x.Generation {
				valid = false
				break
			}
			if at < 0 {
				merged = append(merged, x)
			}
		}
		if valid {
			b.Required = merged
			p.Branches = append(p.Branches, b)
		}
	}
	return p
}

// sourcePlan selects only branches whose normalized groups require the
// chosen source. The read prerequisite belongs to each individual branch,
// never to the union of other read grants of this user.
func sourcePlan(p in.Plan, source string, history bool) in.Plan {
	if history && p.PermissionCode != a.MaterialHistory {
		p = WithRequirement(p, a.MaterialHistory)
	}
	branches := p.Branches
	p.Branches = nil
	switch p.PermissionCode {
	case a.MaterialPreview, a.MaterialDownload, a.MaterialHistory:
	default:
		return p
	}
	for _, b := range branches {
		if b.GrantID == "" || len(b.Required) < 2 || b.Required[0].PermissionCode != p.PermissionCode || b.Required[0].Generation == "" {
			continue
		}
		scope := sourceCode(b.Required[0])
		if (source == "L1" && scope == a.ModelLibrary || source == "L2" && scope == a.ModelViaDevice) &&
			slices.ContainsFunc(b.Required, func(x in.Binding) bool {
				return x.Generation != "" && (source == "L1" && x.PermissionCode == a.ModelRead && x.Mode == in.Global && len(x.Groups) == 0 ||
					source == "L2" && x.PermissionCode == a.DeviceRead && x.Mode == in.Scoped && len(x.Groups) > 0)
			}) {
			p.Branches = append(p.Branches, b)
		}
	}
	return p
}

// MaterialAccess checks a live source and returns exactly the matching
// grants and groups for a receipt or delivery token. Recheck it on every
// request, including partial reads. A missing object is indistinguishable
// from an inaccessible one.
func MaterialAccess(ctx context.Context, v in.View, p in.Plan, source, deviceID, modelID string, history bool) (in.Plan, error) {
	if !uuidOK(modelID) || (source != "L1" && source != "L2") || (source == "L1" && deviceID != "") || (source == "L2" && !uuidOK(deviceID)) {
		return in.Plan{}, invalid("source")
	}
	p = sourcePlan(p, source, history)
	if len(p.Branches) == 0 {
		return p, nil
	}
	db, ok := v.Native().(reader)
	if !ok {
		return in.Plan{}, unavailable()
	}
	var exists bool
	if source == "L1" {
		if db.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM device_models WHERE id=$1 AND deleted_at IS NULL)", modelID).Scan(&exists) != nil {
			return in.Plan{}, unavailable()
		}
		if !exists {
			p.Branches = nil
		}
		return p, nil
	}
	t := target{id: deviceID, subject: p.Subject.ID}
	var groups string
	err := db.QueryRowContext(ctx, `SELECT d.created_by,coalesce((SELECT string_agg(group_id::text,',') FROM device_group_members WHERE device_id=d.id),'')
        FROM devices d JOIN device_models m ON m.id=d.model_id AND m.deleted_at IS NULL
        WHERE d.id=$1 AND d.model_id=$2 AND d.deleted_at IS NULL`, deviceID, modelID).Scan(&t.creator, &groups)
	if errors.Is(err, sql.ErrNoRows) {
		p.Branches = nil
		return p, nil
	}
	if err != nil {
		return in.Plan{}, unavailable()
	}
	t.members = groupIDs(groups)
	branches := p.Branches
	p.Branches = nil
	for _, b := range branches {
		b.Required = slices.Clone(b.Required)
		for i, r := range b.Required {
			if r.PermissionCode != a.DeviceRead {
				continue
			}
			var matching []in.Group
			for _, g := range r.Groups {
				if len(g.Conditions) > 0 && !slices.ContainsFunc(g.Conditions, func(c in.Condition) bool { return !t.matches(c) }) {
					matching = append(matching, g)
				}
			}
			if len(matching) > 0 {
				b.Required[i].Groups = matching
				p.Branches = append(p.Branches, b)
			}
			break
		}
	}
	return p, nil
}
