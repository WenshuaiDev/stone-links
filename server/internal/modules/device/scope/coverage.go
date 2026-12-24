package scope

import (
	"context"
	"math/big"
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
		dynamic := AllTargets(before) || AllTargets(after)
		var groups []string
		var cursor any
		if !dynamic {
			groups = append(IDs(before, a.TargetGroups), IDs(after, a.TargetGroups)...)
			slices.Sort(groups)
			groups = slices.Compact(groups)
		}
		for {
			if dynamic && len(groups) == 0 {
				var err error
				groups, err = targetPage(ctx, db, cursor)
				if err != nil {
					return out, err
				}
			}
			if len(groups) == 0 {
				break
			}
			id := groups[0]
			cursor, groups = id, groups[1:]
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
	case a.MaterialPreview, a.MaterialDownload, a.MaterialHistory:
		return materialCoverage(ctx, db, before, after)
	case a.ConnectionManage:
		return connectionCoverage(ctx, db, before, after)
	case a.AcquisitionRead, a.AcquisitionHistory, a.ChannelManage, a.MetricManage, a.ConnectionRead, a.DeviceRead, a.DeviceUpdate, a.DeviceEnable, a.DeviceDisable, a.DeviceRetire, a.DeviceDelete, a.DeviceHistory, a.DeviceExport, a.BindModel, a.ReplaceModel, a.UnbindModel, a.BatchBindModel:
		return compare(ctx, db, before, after, "devices")
	default:
		return in.Coverage{Uncertain: true}, nil
	}
}

// Resolve dynamic targets in this transaction. Close the cursor before calling
// Reference or evaluating device predicates on the same connection.
func targetPage(ctx context.Context, db reader, cursor any) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id FROM device_groups
 WHERE deleted_at IS NULL AND ($1::uuid IS NULL OR id>$1) ORDER BY id LIMIT 128`, cursor)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			return nil, unavailable()
		}
		ids = append(ids, id)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return ids, nil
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

// Only matching grants for L2 contribute a device predicate. L1 grants
// contribute a model-only row. Grouping the two sides by model preserves
// access if another device still covers it, while reporting the source loss.
func materialCoverage(ctx context.Context, db reader, before, after in.Plan) (in.Coverage, error) {
	var out in.Coverage
	for _, history := range []bool{false, true} {
		if history && before.PermissionCode == a.MaterialHistory {
			break
		}
		leftGlobal := len(sourcePlan(before, "L1", history).Branches) > 0
		rightGlobal := len(sourcePlan(after, "L1", history).Branches) > 0
		devicePlan := func(p in.Plan) in.Plan {
			chosen := sourcePlan(p, "L2", history)
			plan := in.Plan{Subject: p.Subject, PermissionCode: a.DeviceRead}
			for _, b := range chosen.Branches {
				for _, r := range b.Required {
					if r.PermissionCode == a.DeviceRead {
						b.Required = []in.Binding{r}
						plan.Branches = append(plan.Branches, b)
						break
					}
				}
			}
			return plan
		}
		left, right := devicePlan(before), devicePlan(after)
		if !leftGlobal && !rightGlobal && len(left.Branches) == 0 && len(right.Branches) == 0 {
			continue
		}
		l, args, err := Predicate(left, "d", 3)
		if err != nil {
			return out, err
		}
		r, more, err := Predicate(right, "d", 3+len(args))
		if err != nil {
			return out, err
		}
		params := append([]any{leftGlobal, rightGlobal}, args...)
		params = append(params, more...)
		query := `WITH by_source AS (
            SELECT id AS model_id,$1::boolean AS previous,$2::boolean AS updated
            FROM device_models WHERE deleted_at IS NULL AND ($1 OR $2)
            UNION ALL
            SELECT d.model_id,` + l + `,` + r + ` FROM devices d
            JOIN device_models m ON m.id=d.model_id AND m.deleted_at IS NULL
            WHERE d.deleted_at IS NULL AND d.model_id IS NOT NULL
        ), by_model AS (
            SELECT model_id,bool_or(previous) AS previous,bool_or(updated) AS updated,
                bool_or(previous AND NOT updated) AS reduced,bool_or(updated AND NOT previous) AS expanded
            FROM by_source WHERE previous OR updated GROUP BY model_id
        )
        SELECT coalesce(bool_or(previous AND NOT updated),false),
            coalesce(bool_or(updated AND NOT previous),false),
            coalesce(bool_or(previous AND updated),false),
            coalesce(bool_or(reduced AND updated),false),
            coalesce(bool_or(expanded AND previous),false) FROM by_model`
		var result in.Coverage
		err = db.QueryRowContext(ctx, query, params...).Scan(&result.Removed, &result.Added, &result.Retained, &result.SourcesReduced, &result.SourcesAdded)
		if err != nil {
			return out, unavailable()
		}
		out.Removed = out.Removed || result.Removed
		out.Added = out.Added || result.Added
		out.Retained = out.Retained || result.Retained
		out.SourcesReduced = out.SourcesReduced || result.SourcesReduced
		out.SourcesAdded = out.SourcesAdded || result.SourcesAdded
	}
	return out, nil
}

// A grant can keep the recorder and the installed sensor while losing just
// one possible new sensor. Compare sources for the surviving choices as well
// as the union of choices, without constructing every possible triple.
type endpointSources map[string]*big.Int

func (before endpointSources) reduced(after endpointSources, retained *big.Int) bool {
	var lost big.Int
	for grant, peers := range before {
		lost.And(peers, retained)
		if next := after[grant]; next != nil {
			lost.AndNot(&lost, next)
		}
		if lost.Sign() != 0 {
			return true
		}
	}
	return false
}

// A grant contributes a set of possible endpoints. For one empty position
// we union only sets containing the recorder. For a replacement each such
// set must also contain the stored peer. This avoids a products-of-devices
// query and detects loss of a three-party grant even if the per-device
// union has not changed.
func connectionCoverage(ctx context.Context, db reader, before, after in.Plan) (in.Coverage, error) {
	var out in.Coverage
	rows, err := db.QueryContext(ctx, `SELECT d.id,d.created_by,coalesce(string_agg(m.group_id::text,','),'')
		FROM devices d LEFT JOIN device_group_members m ON m.device_id=d.id
		WHERE d.status<>'RETIRED' AND d.deleted_at IS NULL GROUP BY d.id`)
	if err != nil {
		return out, unavailable()
	}
	defer rows.Close()
	positions := map[string]int{}
	old, next := endpointSources{}, endpointSources{}
	add := func(p in.Plan, r endpointSources, t target, index int) {
		for _, b := range p.Branches {
			one := p
			one.Branches = []in.Branch{b}
			if !onItem(one, t) {
				continue
			}
			if r[b.GrantID] == nil {
				r[b.GrantID] = new(big.Int)
			}
			r[b.GrantID].SetBit(r[b.GrantID], index, 1)
		}
	}
	for rows.Next() {
		var item target
		var groups string
		if err = rows.Scan(&item.id, &item.creator, &groups); err != nil {
			return out, unavailable()
		}
		item.members = groupIDs(groups)
		index := len(positions)
		positions[item.id] = index
		add(before, old, item, index)
		add(after, next, item, index)
	}
	if rows.Err() != nil {
		return out, unavailable()
	}
	rows, err = db.QueryContext(ctx, `SELECT DISTINCT c.device_id,coalesce(w.peer_id::text,'')
		FROM device_channels c LEFT JOIN device_connections w ON w.channel_id=c.id AND w.valid_to IS NULL
		WHERE c.deleted_at IS NULL AND c.purpose IN ('EXTERNAL','BUILTIN')`)
	if err != nil {
		return out, unavailable()
	}
	defer rows.Close()
	candidates := func(r endpointSources, host, peer int) (*big.Int, endpointSources) {
		mask, grants := new(big.Int), endpointSources{}
		for grant, branch := range r {
			if branch.Bit(host) == 0 || peer >= 0 && branch.Bit(peer) == 0 {
				continue
			}
			grants[grant] = branch
			mask.Or(mask, branch)
		}
		mask.SetBit(mask, host, 0)
		if peer >= 0 {
			mask.SetBit(mask, peer, 0)
		}
		return mask, grants
	}
	lostReplacement, gainedReplacement := false, false
	for rows.Next() {
		var recorder, sensor string
		if err = rows.Scan(&recorder, &sensor); err != nil {
			return out, unavailable()
		}
		host, found := positions[recorder]
		if !found {
			continue
		}
		peer := -1
		if sensor != "" {
			peer, found = positions[sensor]
			if !found {
				return out, unavailable()
			}
		}
		left, original := candidates(old, host, peer)
		right, updated := candidates(next, host, peer)
		lost, gained := new(big.Int).AndNot(left, right).Sign() != 0, new(big.Int).AndNot(right, left).Sign() != 0
		retained := new(big.Int).And(left, right)
		common := retained.Sign() != 0
		if common {
			out.SourcesReduced = out.SourcesReduced || original.reduced(updated, retained)
			out.SourcesAdded = out.SourcesAdded || updated.reduced(original, retained)
		}
		if peer >= 0 {
			lostReplacement = lostReplacement || lost
			gainedReplacement = gainedReplacement || gained
			// The right to disconnect the existing pair is independent of
			// the existence of any new candidate.
			n, m := len(original), len(updated)
			lost = lost || n > 0 && m == 0
			gained = gained || n == 0 && m > 0
			common = common || n > 0 && m > 0
			out.SourcesReduced = out.SourcesReduced || m > 0 && m < n
			out.SourcesAdded = out.SourcesAdded || n > 0 && m > n
		}
		out.Removed = out.Removed || lost
		out.Added = out.Added || gained
		out.Retained = out.Retained || common
	}
	if rows.Err() != nil {
		return out, unavailable()
	}
	if lostReplacement {
		out.Notice = "失去部分更换组合，仍可分别访问设备不代表可以更换。"
	}
	if gainedReplacement {
		out.Notice += "新增由同一授权覆盖采集仪和两端设备的更换组合。"
	}
	return out, nil
}
