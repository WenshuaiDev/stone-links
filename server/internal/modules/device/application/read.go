package application

import (
	"context"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func visibleGroup(p in.Plan, id string) bool {
	return slices.Contains(scope.IDs(plan(p, a.DeviceRead), a.DevicesByGroup), id) ||
		scope.Matches(plan(p, a.GroupRead), id, "", nil)
}
func groupFilter(p in.Plan) (pg.Query, error) {
	q := pg.Query{}
	read := plan(p, a.DeviceRead)
	err := q.VisibleGroups(scope.IDs(read, a.DevicesByGroup), plan(p, a.GroupRead), read)
	return q, err
}
func queryDevices(db pg.Store, p in.Plan, f *pb.DeviceFilter, ids []string) (pg.Query, error) {
	q := pg.Query{}
	if err := q.Scope(p, "d"); err != nil {
		return q, err
	}
	if len(ids) > 0 {
		q.And("d.id=ANY(" + q.Arg(ids) + "::uuid[])")
	}
	if f == nil {
		return q, nil
	}
	keyword, ok := d.Text(f.GetKeyword(), false, 64)
	if !ok {
		return q, invalid("filter.keyword")
	}
	if keyword != "" {
		pattern := q.Arg(keyword)
		var parts []string
		for _, field := range []string{"device_code", "name", "manufacturer", "model_name", "model_code", "vendor_model", "serial_number"} {
			parts = append(parts, "strpos(lower(d."+field+"),lower("+pattern+"))>0")
		}
		parts = append(parts, "strpos(lower(array_to_string(d.path_names,'/')),lower("+pattern+"))>0")
		q.And(strings.Join(parts, " OR "))
	}
	if len(f.Statuses) > 0 {
		var names []string
		for _, s := range f.Statuses {
			if s < 1 || s > 4 || slices.Contains(names, statusName(s)) {
				return q, invalid("filter.statuses")
			}
			names = append(names, statusName(s))
		}
		q.And("d.status=ANY(" + q.Arg(names) + "::text[])")
	}
	if f.GetAssociationState() == pb.AssociationState_ASSOCIATION_STATE_DIRECT {
		if len(f.ModelIds) > 0 || f.ModelCode != nil {
			return q, invalid("filter.associationState")
		}
		q.And("d.model_id IS NULL")
	} else if f.GetAssociationState() == pb.AssociationState_ASSOCIATION_STATE_LINKED {
		q.And("d.model_id IS NOT NULL")
	} else if f.AssociationState != nil {
		return q, invalid("filter.associationState")
	}
	if f.ModelCode != nil {
		code, ok := d.Text(f.GetModelCode(), true, 64)
		if !ok {
			return q, invalid("filter.modelCode")
		}
		q.And("strpos(d.model_code," + q.Arg(d.Fold(code)) + ")>0")
	}
	if path, err := pathQuery(f.GetPathQuery()); err != nil {
		return q, err
	} else if path != "" {
		q.And("strpos(lower(array_to_string(d.path_names,'/')),lower(" + q.Arg(path) + "))>0")
	}
	if len(f.Manufacturers) > 0 {
		if err := uniqueStrings(f.Manufacturers, "filter.manufacturers", 128, false); err != nil {
			return q, err
		}
		q.And("d.manufacturer=ANY(" + q.Arg(f.Manufacturers) + "::text[])")
	}
	if len(f.TypeIds) > 0 {
		if err := uniqueStrings(f.TypeIds, "filter.typeIds", 36, true); err != nil {
			return q, err
		}
		q.Types(f.TypeIds, f.IncludeDescendants == nil || f.GetIncludeDescendants())
	}
	if len(f.ModelIds) > 0 {
		if err := uniqueStrings(f.ModelIds, "filter.modelIds", 36, true); err != nil {
			return q, err
		}
		q.And("d.model_id=ANY(" + q.Arg(f.ModelIds) + "::uuid[])")
	}
	if len(f.GroupIds) > 0 {
		if f.GetUngrouped() {
			return q, invalid("filter.ungrouped")
		}
		if err := uniqueStrings(f.GroupIds, "filter.groupIds", 36, true); err != nil {
			return q, err
		}
		groups, err := groupFilter(p)
		if err != nil {
			return q, err
		}
		groups.And("g.id=ANY(" + groups.Arg(f.GroupIds) + "::uuid[])")
		total, err := db.GroupCount(groups)
		if err != nil {
			return q, err
		}
		if total != int64(len(f.GroupIds)) {
			return q, invalid("filter.groupIds")
		}
		q.And("EXISTS(SELECT 1 FROM device_group_members m WHERE m.device_id=d.id AND m.group_id=ANY(" + q.Arg(f.GroupIds) + "::uuid[]))")
	}
	if f.GetUngrouped() {
		q.And("NOT EXISTS(SELECT 1 FROM device_group_members m WHERE m.device_id=d.id)")
	}
	if err := dates(&q, "d.created_at", f.CreatedFrom, f.CreatedUntil); err != nil {
		return q, err
	}
	field := f.GetSortBy()
	if f.SortBy == nil {
		field = "createdAt"
	}
	if !q.Sort(field, f.GetDescending() || f.Descending == nil && field == "createdAt") {
		return q, invalid("filter.sortBy")
	}
	return q, nil
}

func allowed(p in.Plan, x pg.Device) bool {
	return scope.Matches(p, x.ID, x.Creator, x.GroupIDs())
}
func available(p in.Plan, x pg.Device) []string {
	var actions []string
	for _, item := range []struct{ code, transition string }{
		{a.DeviceHistory, ""}, {a.DeviceExport, ""}, {a.DeviceUpdate, ""},
		{a.AcquisitionRead, ""}, {a.ConnectionRead, ""},
		{a.DeviceEnable, d.Enable}, {a.DeviceDisable, d.Disable}, {a.DeviceRetire, d.Retire}, {a.DeviceDelete, d.Delete},
	} {
		if !allowed(plan(p, item.code), x) {
			continue
		}
		if item.code == a.DeviceUpdate && x.Status == d.Retired || item.code == a.DeviceRetire && x.Wired {
			continue
		}
		if item.transition != "" {
			_, _, reason := d.Transition(x.Status, item.transition, x.Referenced || len(x.Groups) > 0, false)
			if reason != "" {
				continue
			}
		}
		actions = append(actions, item.code)
	}
	if x.Status != d.Retired {
		codes := []string{a.BindModel, a.BatchBindModel}
		if x.ModelID != "" {
			codes = []string{a.ReplaceModel, a.UnbindModel}
		}
		for _, code := range codes {
			if allowed(plan(p, code), x) {
				actions = append(actions, code)
			}
		}
	}
	return actions
}

func row(p in.Plan, x pg.Device) *pb.DeviceRow {
	r := &pb.DeviceRow{
		DeviceId: x.ID, DeviceCode: x.Code, Name: x.Name, EffectiveType: effective(x.Profile), ModelSummary: summary(x.Profile), Manufacturer: x.Manufacturer, CatalogStamp: x.Stamp, CatalogUpdatedAt: timestamppb.New(x.CatalogUpdated), Ungrouped: len(x.Groups) == 0,
		SerialNumber: x.SerialNumber, Status: status(x.Status), Version: x.Version, MembershipVersion: x.MembershipVersion,
		CreatedAt: timestamppb.New(x.CreatedAt), UpdatedAt: timestamppb.New(x.UpdatedAt), AllowedActions: available(p, x),
	}
	for _, g := range x.Groups {
		if visibleGroup(p, g.ID) {
			r.Groups = append(r.Groups, groupLabel(g))
		}
	}
	return r
}
func detail(p in.Plan, x pg.Device) *pb.DeviceDetail {
	r := &pb.DeviceDetail{Device: row(p, x), Remark: x.Remark, CreatedBy: &pb.Actor{Id: x.Creator, DisplayName: x.CreatorName}, UpdatedBy: &pb.Actor{Id: x.Updater, DisplayName: x.UpdaterName}}
	if x.FirstEnabledAt != nil {
		r.FirstEnabledAt = timestamppb.New(*x.FirstEnabledAt)
	}
	if x.RetiredAt != nil {
		r.RetiredAt = timestamppb.New(*x.RetiredAt)
		r.RetiredBy = &pb.Actor{Id: x.RetiredBy, DisplayName: x.RetiredByName}
		r.RetireReason = &x.RetireReason
		for _, g := range x.RetiredGroups {
			if visibleGroup(p, g.ID) {
				r.RetiredGroups = append(r.RetiredGroups, groupLabel(g))
			}
		}
	}
	return r
}
func readOne(db pg.Store, p in.Plan, id string, lock bool) (pg.Device, error) {
	if !valid(id) {
		return pg.Device{}, invalid("deviceId")
	}
	if lock {
		if err := db.LockDevice(id); err != nil {
			return pg.Device{}, err
		}
	}
	q, err := queryDevices(db, plan(p, a.DeviceRead), nil, []string{id})
	if err != nil {
		return pg.Device{}, err
	}
	devices, err := db.Devices(q, 1, 0)
	if err != nil {
		return pg.Device{}, err
	}
	if len(devices) == 0 {
		return pg.Device{}, missing()
	}
	return devices[0], nil
}

func (s *Service) ListDevices(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ListDevicesRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	q, err := queryDevices(db, p, r.Filter, nil)
	if err != nil {
		return nil, err
	}
	counts, err := db.Distribution(q)
	if err != nil {
		return nil, err
	}
	devices, err := db.Devices(q, int(page.size), page.offset())
	if err != nil {
		return nil, err
	}
	out := &pb.ListDevicesResponse{Total: counts[0] + counts[1] + counts[2] + counts[3], Distribution: &pb.DeviceDistribution{Pending: counts[0], Enabled: counts[1], Disabled: counts[2], Retired: counts[3]}, Page: page.number, PageSize: page.size}
	for _, x := range devices {
		out.Items = append(out.Items, row(p, x))
	}
	return out, nil
}
func (s *Service) GetDevice(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	x, err := readOne(pg.From(ctx, v), p, msg.(*pb.GetDeviceRequest).DeviceId, false)
	if err != nil {
		return nil, err
	}
	return &pb.GetDeviceResponse{Detail: detail(p, x)}, nil
}
func (s *Service) ListDeviceHistory(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ListDeviceHistoryRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	x, err := readOne(db, p, r.DeviceId, false)
	if err != nil {
		return nil, err
	}
	if !allowed(p, x) {
		return nil, fail("FORBIDDEN")
	}
	q := pg.Query{}
	q.And("device_id=" + q.Arg(x.ID))
	if r.EventType != nil {
		if !slices.Contains([]string{"REGISTER", "UPDATE", "IMPORT", "FIRST_ENABLE", "RE_ENABLE", d.Disable, d.Retire, d.Delete, d.Join, d.Leave, "BIND_MODEL", "UNBIND_MODEL", "REPLACE_MODEL", "BATCH_BIND_MODEL", "TYPE_CHANGED", "MODEL_CHANGED"}, *r.EventType) {
			return nil, invalid("eventType")
		}
		q.And("event_type=" + q.Arg(*r.EventType))
	}
	if err = dates(&q, "occurred_at", r.From, r.Until); err != nil {
		return nil, err
	}
	events, total, err := db.History(q, int(page.size), page.offset())
	if err != nil {
		return nil, err
	}
	out := &pb.ListDeviceHistoryResponse{Page: page.number, PageSize: page.size, Total: total}
	for _, e := range events {
		event := &pb.Event{EventId: e.ID, EventType: e.Type, Actor: &pb.Actor{Id: e.ActorID, DisplayName: e.ActorName},
			OccurredAt: timestamppb.New(e.At), Reason: e.Reason, Source: e.Source, Changes: changes(e.Changes), RequestId: e.RequestID,
			OperationId: e.OperationID, BatchId: nonempty(e.BatchID), ItemId: nonempty(e.ItemID), Version: e.Version}
		// A device history grant covers its projected labels, not directory
		// operators or internal identifiers of other batch items.
		if e.Source == "TYPE" && len(plan(p, a.TypeRead).Branches) == 0 ||
			e.Source == "MODEL" && len(plan(p, a.ModelHistory).Branches) == 0 {
			event.Actor, event.BatchId, event.ItemId = nil, nil, nil
		}
		if e.Group.ID != "" && visibleGroup(p, e.Group.ID) {
			event.Group = groupLabel(e.Group)
		}
		out.Items = append(out.Items, event)
	}
	return out, nil
}

// ExportRows applies the complete export predicate before pagination. The
// second result is internal evidence for the delivery guard, never output.
func ExportRows(ctx context.Context, v in.View, p in.Plan, f *pb.DeviceFilter, ids []string) ([]*pb.DeviceDetail, map[string][]string, error) {
	if p.PermissionCode != a.DeviceExport {
		return nil, nil, fail("FORBIDDEN")
	}
	db := pg.From(ctx, v)
	q, err := queryDevices(db, p, f, ids)
	if err != nil {
		return nil, nil, err
	}
	devices, err := db.Devices(q, 10001, 0)
	if err != nil {
		return nil, nil, err
	}
	out := make([]*pb.DeviceDetail, 0, len(devices))
	facts := make(map[string][]string, len(devices))
	for _, x := range devices {
		out = append(out, detail(p, x))
		facts[x.ID] = x.GroupIDs()
	}
	if len(ids) > 0 {
		order := map[string]int{}
		for i, id := range ids {
			order[id] = i
		}
		slices.SortFunc(out, func(x, y *pb.DeviceDetail) int { return order[x.Device.DeviceId] - order[y.Device.DeviceId] })
	}
	return out, facts, nil
}
