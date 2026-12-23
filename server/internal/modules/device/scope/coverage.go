package scope

import (
	"context"
	"slices"

	a "stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// CompareCoverage receives the two complete unions, including surviving
// grants. A scope edit over an empty group changes no current target.
func (provider) CompareCoverage(ctx context.Context, v in.View, before, after in.Plan) (in.Coverage, error) {
	var out in.Coverage
	if before.PermissionCode != after.PermissionCode || before.Subject != after.Subject {
		return out, unavailable()
	}
	db, ok := v.Native().(reader)
	if !ok {
		return out, unavailable()
	}
	switch before.PermissionCode {
	case a.GroupCreate, a.DeviceCreate, a.DeviceImport:
		old, next := len(before.Branches) > 0, len(after.Branches) > 0
		return in.Coverage{Added: !old && next, Removed: old && !next, Retained: old && next}, nil
	case a.MembershipManage:
		groups := append(IDs(before, a.TargetGroups), IDs(after, a.TargetGroups)...)
		slices.Sort(groups)
		for _, id := range slices.Compact(groups) {
			if before.Reference == nil || after.Reference == nil {
				return out, unavailable()
			}
			old, _, _, e := before.Reference(a.DevicesByGroup, id)
			if e != nil {
				return out, e
			}
			next, _, _, e := after.Reference(a.DevicesByGroup, id)
			if e != nil {
				return out, e
			}
			if old && next {
				continue
			}
			for _, joining := range []bool{true, false} {
				left, right := before, after
				if old {
					left.Branches = nil
				}
				if next {
					right.Branches = nil
				}
				membership := "EXISTS(SELECT 1 FROM device_group_members gm WHERE gm.device_id=d.id AND gm.group_id=$1::uuid)"
				if joining {
					membership = "d.status<>'RETIRED' AND NOT " + membership
				}
				err := outcome(ctx, db, &out, left, right, "devices", membership, id, joining)
				if err != nil {
					return out, err
				}
			}
			if out.Added && out.Removed && out.Retained {
				break
			}
		}
		return out, nil
	case a.GroupRead, a.GroupUpdate, a.GroupDelete:
		return compare(ctx, db, before, after, "device_groups")
	default:
		return compare(ctx, db, before, after, "devices")
	}
}

func compare(ctx context.Context, db reader, before, after in.Plan, table string) (in.Coverage, error) {
	var result in.Coverage
	err := outcome(ctx, db, &result, before, after, table, "TRUE", "", false)
	return result, err
}

func outcome(ctx context.Context, db reader, result *in.Coverage, before, after in.Plan, table, restriction, groupID string, joining bool) error {
	var args []any
	if groupID != "" {
		args = append(args, groupID)
	}
	left, values, e := predicate(before, "d", len(args)+1, groupID, joining)
	if e != nil {
		return e
	}
	args = append(args, values...)
	right, values, e := predicate(after, "d", len(args)+1, groupID, joining)
	if e != nil {
		return e
	}
	args = append(args, values...)
	const diff = `SELECT EXISTS(SELECT 1 FROM reach WHERE old AND NOT updated),
 EXISTS(SELECT 1 FROM reach WHERE updated AND NOT old),
 EXISTS(SELECT 1 FROM reach WHERE old AND updated)`
	sql := "WITH reach AS NOT MATERIALIZED (SELECT " + left + " AS old," + right + " AS updated FROM " + table + " d WHERE d.deleted_at IS NULL AND " + restriction + ") " + diff
	var lost, gained, common bool
	if db.QueryRowContext(ctx, sql, args...).Scan(&lost, &gained, &common) != nil {
		return unavailable()
	}
	result.Added = result.Added || gained
	result.Removed = result.Removed || lost
	result.Retained = result.Retained || common
	return nil
}
