package application

import (
	"context"
	"slices"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func loadGroup(db pg.Store, p in.Plan, id string, lock bool) (pg.Group, error) {
	if !valid(id) {
		return pg.Group{}, invalid("groupId")
	}
	if lock {
		if err := db.LockGroup(id); err != nil {
			return pg.Group{}, err
		}
	}
	q := pg.Query{}
	q.And("g.id=" + q.Arg(id))
	if p.PermissionCode == a.MembershipManage {
		if !slices.Contains(scope.IDs(p, a.TargetGroups), id) {
			return pg.Group{}, missing()
		}
	} else if err := q.Scope(plan(p, a.GroupRead), "g"); err != nil {
		return pg.Group{}, err
	}
	var read in.Plan
	if p.PermissionCode == a.GroupRead {
		read = plan(p, a.DeviceRead)
	}
	rows, err := db.Groups(q, read, 1, 0)
	if err != nil {
		return pg.Group{}, err
	}
	if len(rows) == 0 {
		return pg.Group{}, missing()
	}
	return rows[0], nil
}

func groupRow(p in.Plan, g pg.Group) *pb.GroupRow {
	r := &pb.GroupRow{GroupId: g.ID, Name: g.Name, Description: g.Description, Version: g.Version, MemberRevision: g.MemberRevision,
		VisibleCount: g.VisibleCount, CreatedAt: timestamppb.New(g.CreatedAt), UpdatedAt: timestamppb.New(g.UpdatedAt)}
	for _, code := range []string{a.GroupUpdate, a.GroupDelete} {
		if scope.Matches(plan(p, code), g.ID, "", nil) {
			r.AllowedActions = append(r.AllowedActions, code)
		}
	}
	if slices.Contains(scope.IDs(plan(plan(p, a.DeviceRead), a.MembershipManage), a.TargetGroups), g.ID) {
		r.AllowedActions = append(r.AllowedActions, a.MembershipManage)
	}
	return r
}

func (s *Service) ListDeviceGroups(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ListDeviceGroupsRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	q := pg.Query{}
	if err = q.Scope(p, "g"); err != nil {
		return nil, err
	}
	if r.GetKeyword() != "" {
		q.And("strpos(lower(g.name),lower(" + q.Arg(r.GetKeyword()) + "))>0")
	}
	field := r.GetSortBy()
	if r.SortBy == nil {
		field = "createdAt"
	}
	if field != "name" && field != "createdAt" {
		return nil, invalid("sortBy")
	}
	q.Sort(field, r.GetDescending() || r.Descending == nil && field == "createdAt")
	db := pg.From(ctx, v)
	total, err := db.GroupCount(q)
	if err != nil {
		return nil, err
	}
	groups, err := db.Groups(q, plan(p, a.DeviceRead), int(page.size), page.offset())
	if err != nil {
		return nil, err
	}
	out := &pb.ListDeviceGroupsResponse{Page: page.number, PageSize: page.size, Total: total}
	for _, g := range groups {
		out.Items = append(out.Items, groupRow(p, g))
	}
	return out, nil
}
func (s *Service) GetDeviceGroup(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.GetDeviceGroupRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	g, err := loadGroup(db, p, r.GroupId, false)
	if err != nil {
		return nil, err
	}
	out := &pb.GetDeviceGroupResponse{Page: page.number, PageSize: page.size, Group: groupRow(p, g)}
	read := plan(p, a.DeviceRead)
	if len(read.Branches) == 0 {
		return out, nil
	}
	q := pg.Query{}
	if err = q.Scope(read, "d"); err != nil {
		return nil, err
	}
	q.And("EXISTS(SELECT 1 FROM device_group_members m WHERE m.device_id=d.id AND m.group_id=" + q.Arg(g.ID) + ")")
	if r.Status != nil {
		q.And("d.status=" + q.Arg(statusName(*r.Status)))
	}
	out.Total, err = db.DeviceCount(q)
	if err != nil {
		return nil, err
	}
	devices, err := db.Devices(q, int(page.size), page.offset())
	if err != nil {
		return nil, err
	}
	for _, x := range devices {
		out.Items = append(out.Items, row(read, x))
	}
	return out, nil
}

func groupInput(name, description string) (string, string, error) {
	n, ok := d.Text(name, true, 80)
	if !ok {
		return "", "", invalid("name")
	}
	desc, ok := d.Text(description, false, 500)
	if !ok {
		return "", "", invalid("description")
	}
	return n, desc, nil
}
func (s *Service) CreateDeviceGroup(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.CreateDeviceGroupRequest)
	name, desc, err := groupInput(r.Name, r.GetDescription())
	if err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	op, replay, err := begin(ctx, db, p, r.OperationId, "", "", []string{name, desc})
	if err != nil {
		return nil, err
	}
	if replay {
		return &pb.CreateDeviceGroupResponse{Receipt: receipt(op)}, nil
	}
	id, err := db.AddGroup(name, desc, p.Subject.ID)
	if err != nil {
		return nil, err
	}
	rec, err := conclude(ctx, db, op, id, 1, a.GroupDomain, "CREATE")
	return &pb.CreateDeviceGroupResponse{Receipt: rec}, err
}
func (s *Service) UpdateDeviceGroup(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.UpdateDeviceGroupRequest)
	name, desc, err := groupInput(r.Name, r.GetDescription())
	if err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	op, replay, err := begin(ctx, db, p, r.OperationId, "", "", []any{r.GroupId, r.ExpectedVersion, name, desc})
	if err != nil {
		return nil, err
	}
	if replay {
		rec, err := operationReceipt(db, p, op)
		return &pb.UpdateDeviceGroupResponse{Receipt: rec}, err
	}
	g, err := loadGroup(db, p, r.GroupId, true)
	if err != nil {
		return nil, err
	}
	if !scope.Matches(p, g.ID, "", nil) {
		return nil, fail("FORBIDDEN")
	}
	if g.Version != r.ExpectedVersion {
		return nil, fail("VERSION_CONFLICT")
	}
	if g.Name == name && g.Description == desc {
		return nil, invalid("name")
	}
	if err = db.EditGroup(g, name, desc, p.Subject.ID); err != nil {
		return nil, err
	}
	rec, err := conclude(ctx, db, op, g.ID, g.Version+1, a.GroupDomain, "name,description")
	if err != nil {
		return nil, err
	}
	latest, err := loadGroup(db, p, g.ID, false)
	if err != nil {
		return nil, err
	}
	return &pb.UpdateDeviceGroupResponse{Receipt: rec, Group: groupRow(p, latest)}, nil
}
func checkDeletion(db pg.Store, p in.Plan, id string, version, membership int64, lock bool) (pg.Group, []string, string, error) {
	g, err := loadGroup(db, p, id, lock)
	if err != nil {
		return g, nil, "", err
	}
	if !scope.Matches(p, g.ID, "", nil) {
		return g, nil, "", fail("FORBIDDEN")
	}
	if g.Version != version || g.MemberRevision != membership {
		return g, nil, "", fail("VERSION_CONFLICT")
	}
	empty, err := db.Empty(g.ID)
	if err != nil {
		return g, nil, "", err
	}
	if !empty {
		return g, nil, "", conflict("GROUP_NOT_EMPTY", "groupId")
	}
	if p.Reference == nil {
		return g, nil, "", fail("DEPENDENCY_UNAVAILABLE")
	}
	var revisions, actions []string
	for _, key := range []string{a.DevicesByGroup, a.TargetGroups, a.SelectedGroups} {
		_, codes, rev, err := p.Reference(key, id)
		if err != nil {
			return g, nil, "", err
		}
		revisions = append(revisions, rev)
		actions = append(actions, codes...)
	}
	slices.Sort(actions)
	return g, slices.Compact(actions), fingerprint(revisions), nil
}

func (s *Service) PreviewGroupDeletion(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.PreviewGroupDeletionRequest)
	g, actions, impact, err := checkDeletion(pg.From(ctx, v), p, r.GroupId, r.ExpectedVersion, r.ExpectedMemberRevision, false)
	if err != nil {
		return nil, err
	}
	token, expiry, err := s.save(ctx, p, &preview{Group: g.GroupLabel, GroupVersion: g.Version, MemberRevision: g.MemberRevision, Impact: impact})
	if err != nil {
		return nil, err
	}
	return &pb.PreviewGroupDeletionResponse{Preview: &pb.Preview{PreviewToken: token, ExpiresAt: expiry, Summary: "删除空组「" + g.Name + "」",
		Warnings: []string{"未失效授权将失去该组引用，同名重建也不会恢复。其他授权仍可能保留访问。"}, AffectedActions: actions}}, nil
}
func (s *Service) DeleteDeviceGroup(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.DeleteDeviceGroupRequest)
	db := pg.From(ctx, v)
	op, replay, err := begin(ctx, db, p, r.OperationId, r.PreviewToken, "", nil)
	if err != nil {
		return nil, err
	}
	if replay {
		rec, err := operationReceipt(db, p, op)
		return &pb.DeleteDeviceGroupResponse{Receipt: rec}, err
	}
	x, err := s.load(ctx, p, r.PreviewToken)
	if err != nil {
		return nil, err
	}
	group, _, impact, err := checkDeletion(db, sourceBound(p, x.Access), x.Group.ID, x.GroupVersion, x.MemberRevision, true)
	if err != nil {
		return nil, err
	}
	if impact != x.Impact {
		return nil, stale()
	}
	if err = db.DeleteGroup(group, p.Subject.ID); err != nil {
		return nil, err
	}
	rec, err := conclude(ctx, db, op, group.ID, group.Version+1, a.GroupDomain, "DELETE")
	return &pb.DeleteDeviceGroupResponse{Receipt: rec}, err
}

func groupLabels(db pg.Store, q pg.Query, keyword string, page page) ([]*pb.GroupLabel, int64, error) {
	if keyword != "" {
		q.And("strpos(lower(g.name),lower(" + q.Arg(keyword) + "))>0")
	}
	q.Sort("name", false)
	total, err := db.GroupCount(q)
	if err != nil {
		return nil, 0, err
	}
	groups, err := db.Groups(q, in.Plan{}, int(page.size), page.offset())
	if err != nil {
		return nil, 0, err
	}
	var out []*pb.GroupLabel
	for _, g := range groups {
		out = append(out, groupLabel(g.GroupLabel))
	}
	return out, total, nil
}

func (s *Service) ListVisibleDeviceGroups(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ListVisibleDeviceGroupsRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	q, err := groupFilter(p)
	if err != nil {
		return nil, err
	}
	items, total, err := groupLabels(pg.From(ctx, v), q, r.GetKeyword(), page)
	return &pb.ListVisibleDeviceGroupsResponse{Page: page.number, PageSize: page.size, Items: items, Total: total}, err
}
func (s *Service) ListMembershipOptions(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ListMembershipOptionsRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	q := pg.Query{}
	out := &pb.ListMembershipOptionsResponse{Page: page.number, PageSize: page.size}
	if r.GroupId == nil {
		q.And("g.id=ANY(" + q.Arg(scope.IDs(p, a.TargetGroups)) + "::uuid[])")
		out.Groups, out.Total, err = groupLabels(db, q, r.GetKeyword(), page)
		return out, err
	}
	g, err := loadGroup(db, p, *r.GroupId, false)
	if err != nil {
		return nil, err
	}
	if p.Reference == nil {
		return nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	blocked, _, _, err := p.Reference(a.DevicesByGroup, g.ID)
	if err != nil {
		return nil, err
	}
	if blocked {
		return nil, fail("SELF_OPERATION_FORBIDDEN")
	}
	if err = q.Transfer(p, g.ID, r.Joining); err != nil {
		return nil, err
	}
	member := "EXISTS(SELECT 1 FROM device_group_members m WHERE m.device_id=d.id AND m.group_id=" + q.Arg(g.ID) + ")"
	if r.Joining {
		q.And("d.status<>'RETIRED' AND NOT " + member)
	} else {
		q.And(member)
	}
	if r.GetKeyword() != "" {
		pattern := q.Arg(r.GetKeyword())
		q.And("strpos(lower(d.name),lower(" + pattern + "))>0 OR strpos(lower(d.device_code),lower(" + pattern + "))>0")
	}
	out.Total, err = db.DeviceCount(q)
	if err != nil {
		return nil, err
	}
	devices, err := db.Devices(q, int(page.size), page.offset())
	if err != nil {
		return nil, err
	}
	for _, x := range devices {
		out.Devices = append(out.Devices, label(x))
	}
	return out, nil
}
