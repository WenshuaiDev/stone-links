package application

import (
	"context"
	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
	"strings"
)

func input(x d.Profile) *pb.DeviceInput {
	out := &pb.DeviceInput{DeviceCode: nonempty(x.Code), Name: x.Name, SerialNumber: nonempty(x.SerialNumber), Remark: nonempty(x.Remark)}
	if x.ModelID != "" {
		out.Profile = &pb.DeviceInput_ModelId{ModelId: x.ModelID}
	} else if x.TypeID != "" {
		out.Profile = &pb.DeviceInput_Direct{Direct: &pb.DirectProfile{TypeId: x.TypeID, Manufacturer: nonempty(x.Manufacturer)}}
	} else {
		return nil
	}
	return out
}
func mergeCatalog(x *d.Profile, o pg.Option) {
	o.Code, o.Name, o.SerialNumber, o.Remark = x.Code, x.Name, x.SerialNumber, x.Remark
	if o.ModelID == "" {
		o.Manufacturer = x.Manufacturer
	}
	*x = o.Profile
}
func matchesTarget(x pg.Device, t *pb.Target) bool {
	return x.Version == t.ExpectedVersion && x.MembershipVersion == t.ExpectedMembershipVersion && x.Stamp == t.CatalogStamp
}
func changePatch(db pg.Store, x pg.Device, r *pb.DevicePatch) (d.Profile, error) {
	next := x.Profile
	if r == nil || len(r.ChangedFields) == 0 {
		return next, invalid("input.changedFields")
	}
	fields := []*string{nil, r.DeviceCode, r.Name, r.SerialNumber, r.Remark, r.DirectTypeId, r.DirectManufacturer}
	seen := map[pb.DeviceField]bool{}
	for _, f := range r.ChangedFields {
		if f <= 0 || int(f) >= len(fields) || seen[f] || fields[f] == nil || (x.ModelID != "" && f >= pb.DeviceField_DEVICE_FIELD_DIRECT_TYPE_ID) {
			return next, invalid("input.changedFields")
		}
		seen[f] = true
	}
	for i, val := range fields {
		if val != nil && !seen[pb.DeviceField(i)] {
			return next, invalid("input.changedFields")
		}
	}
	if r.Name != nil {
		next.Name = *r.Name
	}
	if r.DeviceCode != nil {
		next.Code = *r.DeviceCode
	}
	if r.SerialNumber != nil {
		next.SerialNumber = *r.SerialNumber
	}
	if r.Remark != nil {
		next.Remark = *r.Remark
	}
	if r.DirectManufacturer != nil {
		next.Manufacturer = *r.DirectManufacturer
	}
	if r.DirectTypeId != nil && x.TypeID != *r.DirectTypeId {
		if !valid(*r.DirectTypeId) {
			return next, invalid("input.directTypeId")
		}
		o, err := db.Resolve(*r.DirectTypeId, "")
		if err != nil {
			return next, err
		}
		mergeCatalog(&next, o)
	}
	return next, nil
}
func event(ctx context.Context, op pg.Operation, item string) pg.Event {
	m := in.AuditFrom(ctx)
	return pg.Event{ActorID: op.Actor, ActorName: actorName(ctx), Source: "MANUAL",
		BatchID: op.Batch, ItemID: item, OperationID: op.ID, RequestID: m.RequestID, ClientRequestID: m.ClientRequestID}
}

func targetOK(target *pb.Target) error {
	if target == nil || !valid(target.DeviceId) {
		return invalid("deviceId")
	}
	if target.CatalogStamp == "" {
		return invalid("catalogStamp")
	}
	if target.ExpectedVersion <= 0 {
		return invalid("expectedVersion")
	}
	if target.ExpectedMembershipVersion <= 0 {
		return invalid("expectedMembershipVersion")
	}
	return nil
}

func checkEdit(x pg.Device, p in.Plan, target *pb.Target, codePresent bool, next *d.Profile) error {
	if !allowed(p, x) {
		return fail("FORBIDDEN")
	}
	if !matchesTarget(x, target) {
		return fail("VERSION_CONFLICT")
	}
	if reason := d.EditStatus(x.Status, x.FirstEnabledAt != nil, codePresent, next.Code); reason != "" {
		if reason == "INVALID_ARGUMENT" {
			return invalid("input.deviceCode")
		}
		return conflict(reason, "input.deviceCode")
	}
	if !codePresent {
		next.Code = x.Code
	}
	return nil
}

func duplicateFacts(db pg.Store, next d.Profile, old pg.Device, batch string) ([]pg.Match, error) {
	if next.Code != "" && next.Code != old.Code {
		taken, err := db.Occupied([]string{next.Code}, old.ID)
		if err != nil {
			return nil, err
		}
		if taken[next.Code] {
			return nil, conflict("CODE_TAKEN", "input.deviceCode")
		}
	}
	if next.DuplicateKey() == "" || next.ModelID == old.ModelID && next.Manufacturer == old.Manufacturer && next.SerialNumber == old.SerialNumber {
		return nil, nil
	}
	matches, err := db.Duplicates([]d.Profile{next}, old.ID, batch)
	return matches[next.DuplicateKey()], err
}
func visibleMatches(db pg.Store, p in.Plan, matches []pg.Match) (map[string][]*pb.DeviceLabel, error) {
	if len(matches) == 0 {
		return nil, nil
	}
	ids := make([]string, len(matches))
	for i, m := range matches {
		ids[i] = m.ID
	}
	q, err := queryDevices(db, plan(p, a.DeviceRead), nil, ids)
	if err != nil {
		return nil, err
	}
	rows, err := db.Devices(q, len(ids), 0)
	if err != nil {
		return nil, err
	}
	out := map[string][]*pb.DeviceLabel{}
	for _, x := range rows {
		k := x.DuplicateKey()
		if len(out[k]) < 20 {
			out[k] = append(out[k], label(x))
		}
	}
	return out, nil
}
func (s *Service) previewProfile(ctx context.Context, v in.View, p in.Plan, r *pb.DeviceInput, patch *pb.DevicePatch, target *pb.Target) (*pb.Preview, error) {
	change := &preview{Target: target}
	db := pg.From(ctx, v)
	out := &pb.Preview{}
	old := pg.Device{}
	if p.PermissionCode == a.DeviceUpdate {
		if err := targetOK(target); err != nil {
			return nil, err
		}
		var err error
		old, err = readOne(db, p, target.DeviceId, false)
		if err != nil {
			return nil, err
		}
		if !allowed(p, old) {
			return nil, fail("FORBIDDEN")
		}
		change.Profile, err = changePatch(db, old, patch)
		if err != nil {
			return nil, err
		}
		if bad := change.Profile.Normalize(); bad != "" {
			return nil, invalid("input." + bad)
		}
		change.CodePresent = patch.DeviceCode != nil
		if err = checkEdit(old, p, target, change.CodePresent, &change.Profile); err != nil {
			return nil, err
		}
		change.OldKey = old.DuplicateKey()
		out.Changes = changes(old.Diff(change.Profile))
		out.Summary = "请确认资料变更"
		if old.TypeID != change.Profile.TypeID {
			out.Warnings = append(out.Warnings, acquisitionNotice)
		}
		if len(out.Changes) == 0 {
			return nil, invalid("input")
		}
	} else {
		if r == nil {
			return nil, invalid("input")
		}
		x := d.Profile{Code: r.GetDeviceCode(), Name: r.Name, Manufacturer: r.GetDirect().GetManufacturer(), SerialNumber: r.GetSerialNumber(), Remark: r.GetRemark()}
		if bad := x.Normalize(); bad != "" {
			return nil, invalid("input." + bad)
		}
		if x.Code != "" {
			taken, err := db.Occupied([]string{x.Code}, "")
			if err != nil {
				return nil, err
			}
			if taken[x.Code] {
				return nil, conflict("CODE_TAKEN", "input.deviceCode")
			}
		}
		if !valid(r.GetDirect().GetTypeId()) && !valid(r.GetModelId()) {
			return nil, invalid("input.profile")
		}
		o, err := db.Resolve(r.GetDirect().GetTypeId(), r.GetModelId())
		if err != nil {
			return nil, err
		}
		mergeCatalog(&x, o)
		change.Profile = x
		code := change.Profile.Code
		if code == "" {
			code = "保存时自动分配"
		}
		out.Summary = code + "，登记后状态为待启用，默认不加入分组"
	}
	out.Input = input(change.Profile)
	out.EffectiveType = effective(change.Profile)
	out.ModelSummary = summary(change.Profile)
	out.Manufacturer = nonempty(change.Profile.Manufacturer)
	matches, err := duplicateFacts(db, change.Profile, old, "")
	if err != nil {
		return nil, err
	}
	change.Matches = fingerprint(matches)
	if len(matches) > 0 {
		out.Duplicate = true
		out.Warnings = append(out.Warnings, "厂商和出厂序列号相同，疑似重复")
		visible, err := visibleMatches(db, p, matches)
		if err != nil {
			return nil, err
		}
		out.Matches = visible[change.Profile.DuplicateKey()]
	}
	out.PreviewToken, out.ExpiresAt, err = s.save(ctx, p, change)
	return out, err
}
func (s *Service) PreviewRegistration(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	result, err := s.previewProfile(ctx, v, p, msg.(*pb.PreviewRegistrationRequest).Input, nil, nil)
	return &pb.PreviewRegistrationResponse{Preview: result}, err
}
func (s *Service) PreviewDeviceUpdate(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.PreviewDeviceUpdateRequest)
	result, err := s.previewProfile(ctx, v, p, nil, r.Input, r.Target)
	return &pb.PreviewDeviceUpdateResponse{Preview: result}, err
}

// Registration from either input path shares the same allocator, duplicate
// serialization, event format and transaction. A file's sibling rows only
// bypass a duplicate that was part of the confirmed preview.
func register(db pg.Store, next d.Profile, matches string, confirmed bool, reserved map[string]bool, e pg.Event) (string, string, error) {
	if err := db.LockCatalog(); err != nil {
		return "", "", err
	}
	if next.Code != "" {
		if err := db.Lock("device-code:" + next.Code); err != nil {
			return "", "", err
		}
	}
	o, err := db.Resolve(next.TypeID, next.ModelID)
	if err != nil {
		return "", "", err
	}
	if o.Stamp != next.Stamp {
		return "", "", stale()
	}
	if err := db.LockDuplicates(next.DuplicateKey()); err != nil {
		return "", "", err
	}
	actual, err := duplicateFacts(db, next, pg.Device{}, e.BatchID)
	if err != nil {
		return "", "", err
	}
	if fingerprint(actual) != matches {
		return "", "", stale()
	}
	if len(actual) > 0 && !confirmed {
		return "", "", conflict("DUPLICATE_CONFIRM_REQUIRED", "confirmDuplicate")
	}
	id, code, err := db.Register(next, e.ActorID, e.ActorName, reserved)
	if err != nil {
		return "", "", err
	}
	next.Code = code
	e.DeviceID = id
	e.Version = 1
	e.MembershipVersion = 1
	e.Type = "REGISTER"
	if e.BatchID != "" {
		e.Type = "IMPORT"
		e.Source = "EXCEL"
	}
	e.Changes = d.Profile{}.Diff(next)
	return id, code, db.Append(e)
}

func (s *Service) confirmProfile(ctx context.Context, v in.View, p in.Plan, id, token string, confirmed bool) (*pb.Receipt, *pb.DeviceRow, error) {
	db := pg.From(ctx, v)
	op, replay, err := begin(ctx, db, p, id, token, "", confirmed)
	if err != nil {
		return nil, nil, err
	}
	var rec *pb.Receipt
	if replay {
		rec, err = operationReceipt(db, p, op)
		if err != nil || rec.TargetId == nil {
			return rec, nil, err
		}
	} else {
		change, err := s.load(ctx, p, token)
		if err != nil {
			return nil, nil, err
		}
		fixed := sourceBound(p, change.Access)
		if len(fixed.Branches) == 0 {
			return nil, nil, stale()
		}
		e := event(ctx, op, "")
		version, summary := int64(1), "REGISTER"
		if change.Target == nil {
			op.Target, _, err = register(db, change.Profile, change.Matches, confirmed, nil, e)
			if err != nil {
				return nil, nil, err
			}
		} else {
			op.Target = change.Target.DeviceId
			if err = db.LockCatalog(); err != nil {
				return nil, nil, err
			}
			if change.CodePresent {
				if err = db.Lock("device-code:" + change.Profile.Code); err != nil {
					return nil, nil, err
				}
			}
			if err = db.LockDuplicates(change.OldKey, change.Profile.DuplicateKey()); err != nil {
				return nil, nil, err
			}
			old, err := readOne(db, p, op.Target, true)
			if err != nil {
				return nil, nil, err
			}
			if err = checkEdit(old, fixed, change.Target, change.CodePresent, &change.Profile); err != nil {
				return nil, nil, err
			}
			if change.Profile.TypeID != old.TypeID {
				o, err := db.Resolve(change.Profile.TypeID, "")
				if err != nil {
					return nil, nil, err
				}
				if o.Stamp != change.Profile.Stamp {
					return nil, nil, stale()
				}
			}
			actual, err := duplicateFacts(db, change.Profile, old, "")
			if err != nil {
				return nil, nil, err
			}
			if fingerprint(actual) != change.Matches {
				return nil, nil, stale()
			}
			if len(actual) > 0 && !confirmed {
				return nil, nil, conflict("DUPLICATE_CONFIRM_REQUIRED", "confirmDuplicate")
			}
			version = old.Version + 1
			e.Type = "UPDATE"
			e.DeviceID = old.ID
			e.Version = version
			e.MembershipVersion = old.MembershipVersion
			e.Changes = old.Diff(change.Profile)
			if len(e.Changes) == 0 {
				return nil, nil, stale()
			}
			if err = db.Edit(old, change.Profile, p.Subject.ID, e.ActorName); err != nil {
				return nil, nil, err
			}
			if err = db.Append(e); err != nil {
				return nil, nil, err
			}
			var fields []string
			for _, f := range e.Changes {
				fields = append(fields, f.Field)
			}
			summary = strings.Join(fields, ",")
		}
		rec, err = conclude(ctx, db, op, op.Target, version, a.DeviceDomain, summary)
		if err != nil {
			return nil, nil, err
		}
	}
	x, err := readOne(db, p, op.Target, false)
	if err != nil {
		return nil, nil, err
	}
	if replay {
		unchanged, err := db.Unchanged(op, x)
		if err != nil || !unchanged {
			return rec, nil, err
		}
	}
	return rec, row(p, x), nil
}
func (s *Service) RegisterDevice(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.RegisterDeviceRequest)
	rec, x, err := s.confirmProfile(ctx, v, p, r.OperationId, r.PreviewToken, r.GetConfirmDuplicate())
	return &pb.RegisterDeviceResponse{Receipt: rec, Device: x}, err
}
func (s *Service) UpdateDevice(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.UpdateDeviceRequest)
	rec, x, err := s.confirmProfile(ctx, v, p, r.OperationId, r.PreviewToken, r.GetConfirmDuplicate())
	return &pb.UpdateDeviceResponse{Receipt: rec, Device: x}, err
}
