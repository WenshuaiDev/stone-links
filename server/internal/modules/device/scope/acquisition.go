package scope

import (
	"context"
	"database/sql"
	"errors"
	"slices"

	a "stone-links/server/internal/access"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func requested(fields []in.ContextValue, key string) string {
	v := field(fields, key)
	if v.StringValue != nil {
		return *v.StringValue
	}
	if v.Identifier != nil {
		return *v.Identifier
	}
	return ""
}
func flag(fields []in.ContextValue, key string) bool {
	value := field(fields, key).Boolean
	return value != nil && *value
}

// Resolve the requested intent first. Missing or contradictory context must
// never downgrade a compound action to a single-target inspection.
func validateAcquisition(code, device string, fields []in.ContextValue) error {
	for _, f := range fields {
		if f.Value.Identifier != nil && !uuidOK(*f.Value.Identifier) {
			return invalid("context." + f.Name)
		}
	}
	intent, channel := requested(fields, "intent"), requested(fields, "channel_id")
	conn, metric := requested(fields, "connection_id"), requested(fields, "metric_id")
	local, proposed := flag(fields, "local"), flag(fields, "proposed")
	switch code {
	case a.ConnectionRead:
		if peer := requested(fields, "peer_id"); peer == "" || peer == device {
			return invalid("context.peer_id")
		}
	case a.AcquisitionHistory:
		if intent == "" && conn == "" {
			return nil
		}
		if intent != "HISTORY" || conn == "" {
			return invalid("context.connection_id")
		}
	case a.ConnectionManage:
		old, next := requested(fields, "old_peer_id"), requested(fields, "new_peer_id")
		if channel == "" || !slices.Contains([]string{"CONNECT", "DISCONNECT", "REPLACE"}, intent) ||
			(intent != "CONNECT") != (old != "") || (intent != "CONNECT") != (conn != "") ||
			(intent != "DISCONNECT") != (next != "") || old == next || old == device || next == device {
			return invalid("context")
		}
	case a.ChannelManage:
		if !slices.Contains([]string{"CREATE", "EDIT", "LABEL", "DELETE", "WITH_METRICS"}, intent) ||
			(channel == "") != proposed || intent != "WITH_METRICS" && proposed != (intent == "CREATE") {
			return invalid("context")
		}
	case a.MetricManage:
		if !slices.Contains([]string{"CREATE", "EDIT", "LABEL", "END", "REPLACE", "WITH_CHANNEL"}, intent) ||
			local && proposed || (channel == "") != (local || proposed) || proposed && metric != "" ||
			intent != "WITH_CHANNEL" && (proposed || (intent == "CREATE") != (metric == "")) || intent == "WITH_CHANNEL" && local {
			return invalid("context")
		}
	}
	return nil
}

func onItem(p in.Plan, t target) bool { return Matches(p, t.id, t.creator, t.members) }

func inspectAcquisition(ctx context.Context, db reader, p in.Plan, item target, status string, fields []in.ContextValue) (bool, error) {
	intent, channel := requested(fields, "intent"), requested(fields, "channel_id")
	connection, metric := requested(fields, "connection_id"), requested(fields, "metric_id")
	if p.PermissionCode == a.AcquisitionHistory || p.PermissionCode == a.ConnectionRead {
		peer := requested(fields, "peer_id")
		if p.PermissionCode == a.AcquisitionHistory {
			if intent == "" {
				return true, nil
			}
			err := db.QueryRowContext(ctx, `SELECT CASE WHEN device_id=$1 THEN peer_id ELSE device_id END FROM device_connections
				WHERE id=$2 AND (device_id=$1 OR peer_id=$1)`, item.id, connection).Scan(&peer)
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			if err != nil {
				return false, unavailable()
			}
		}
		other, _, _, err := inspectDevice(ctx, db, peer)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, unavailable()
		}
		read := p.Related[a.ConnectionRead]
		if !onItem(read, item) || !onItem(read, other) {
			return false, nil
		}
		if p.PermissionCode == a.AcquisitionHistory {
			return onItem(p.Related[a.AcquisitionHistory], other), nil
		}
		var linked bool
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM device_connections WHERE valid_to IS NULL AND
			((device_id=$1 AND peer_id=$2) OR (device_id=$2 AND peer_id=$1)))`, item.id, peer).Scan(&linked)
		return linked, err
	}
	if status == d.Retired {
		return false, nil
	}
	purpose := ""
	if channel != "" {
		err := db.QueryRowContext(ctx, "SELECT purpose FROM device_channels WHERE id=$1 AND device_id=$2 AND deleted_at IS NULL", channel, item.id).Scan(&purpose)
		if errors.Is(err, sql.ErrNoRows) {
			return false, invalid("context.channel_id")
		}
		if err != nil {
			return false, unavailable()
		}
	}
	if p.PermissionCode == a.ConnectionManage {
		if purpose != "EXTERNAL" && purpose != "BUILTIN" {
			return false, nil
		}
		old, next := requested(fields, "old_peer_id"), requested(fields, "new_peer_id")
		// The old endpoint is always the stored endpoint. Never authorise a
		// replacement against a different old ID supplied by the caller.
		var current, peer string
		err := db.QueryRowContext(ctx, "SELECT id,peer_id FROM device_connections WHERE channel_id=$1 AND valid_to IS NULL", channel).Scan(&current, &peer)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return false, unavailable()
		}
		if intent == "CONNECT" && current != "" {
			return false, nil
		}
		if current != connection || peer != old {
			return false, invalid("context.connection_id")
		}
		for _, id := range []string{peer, next} {
			if id == "" {
				continue
			}
			t, state, _, e := inspectDevice(ctx, db, id)
			if errors.Is(e, sql.ErrNoRows) {
				return false, nil
			}
			if e != nil {
				return false, unavailable()
			}
			if state == d.Retired || !onItem(p, t) {
				return false, nil
			}
		}
		return true, nil
	}
	if metric != "" {
		var valid bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM device_metrics WHERE id=$1 AND device_id=$2
			AND channel_id IS NOT DISTINCT FROM nullif($3,'')::uuid AND valid_to IS NULL)`, metric, item.id, channel).Scan(&valid); err != nil {
			return false, unavailable()
		}
		if !valid {
			return false, invalid("context.metric_id")
		}
	}
	if purpose == "SHARED" && (p.PermissionCode == a.MetricManage || intent == "WITH_METRICS") {
		return false, nil
	}
	if intent == "DELETE" {
		var eligible bool
		err := db.QueryRowContext(ctx, `SELECT NOT ever_enabled
			AND NOT EXISTS(SELECT FROM device_connections WHERE channel_id=$1)
			AND NOT EXISTS(SELECT FROM device_metrics WHERE channel_id=$1)
			AND NOT EXISTS(SELECT FROM device_channels WHERE parent_id=$1 AND deleted_at IS NULL)
			FROM device_channels WHERE id=$1`, channel).Scan(&eligible)
		return eligible, err
	}
	if intent == "WITH_METRICS" {
		p = WithRequirement(p, a.MetricManage)
	}
	if intent == "WITH_CHANNEL" {
		p = WithRequirement(p, a.ChannelManage)
	}
	if !onItem(p, item) {
		return false, nil
	}
	if channel == "" || intent == "LABEL" {
		return true, nil
	}
	// For a shared parent, changes also affect the independent endpoints
	// connected via logical children. P47 and P48 apply only to the host.
	rows, err := db.QueryContext(ctx, `SELECT d.id,d.created_by,
		coalesce((SELECT string_agg(group_id::text,',') FROM device_group_members WHERE device_id=d.id),'')
		FROM device_channels c JOIN device_connections w ON w.channel_id=c.id AND w.valid_to IS NULL
		JOIN devices d ON d.id=w.peer_id WHERE c.id=$1 OR c.parent_id=$1`, channel)
	if err != nil {
		return false, unavailable()
	}
	defer rows.Close()
	both := WithRequirement(p, a.ConnectionManage)
	wire := p.Related[a.ConnectionManage]
	wire.Branches = slices.DeleteFunc(slices.Clone(wire.Branches), func(b in.Branch) bool {
		return !slices.ContainsFunc(both.Branches, func(j in.Branch) bool { return j.GrantID == b.GrantID })
	})
	for rows.Next() {
		var t target
		var groups string
		if err := rows.Scan(&t.id, &t.creator, &groups); err != nil {
			return false, unavailable()
		}
		t.members = groupIDs(groups)
		if !onItem(both, item) || !onItem(wire, t) {
			return false, nil
		}
	}
	if rows.Err() != nil {
		return false, unavailable()
	}
	return true, nil
}
