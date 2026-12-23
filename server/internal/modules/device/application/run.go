package application

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func Cleanup(ctx context.Context, db *sql.DB) error { return pg.Cleanup(ctx, db) }

type execution interface {
	proto.Message
	GetOperationId() string
	GetBatchId() string
	GetPreviewToken() string
	GetContinuation() string
}

func (s *Service) freeze(ctx context.Context, db pg.Store, p in.Plan, r execution, confirmed []int32) (bool, error) {
	id := r.GetBatchId()
	token := r.GetPreviewToken()
	var proof any = confirmed
	decisions := map[string]*pb.BindingDecision{}
	if bind, ok := r.(*pb.BatchBindDeviceModelRequest); ok {
		proof = bind.Confirmations
		for _, c := range bind.Confirmations {
			if c == nil || !valid(c.ItemId) || decisions[c.ItemId] != nil {
				return false, invalid("confirmations")
			}
			decisions[c.ItemId] = c
		}
	}
	op, replay, err := begin(ctx, db, p, r.GetOperationId(), token, id, proof)
	if err != nil {
		return false, err
	}
	if replay {
		return false, nil
	}
	x, err := s.load(ctx, p, token)
	if err != nil {
		return false, err
	}
	b := x.Batch
	if b == nil || b.ID != id {
		return false, stale()
	}
	b.Access = x.Access
	if len(sourceBound(p, b.Access).Branches) == 0 {
		return false, stale()
	}
	choices := map[int32]bool{}
	for _, n := range confirmed {
		if choices[n] {
			return false, invalid("confirmedRowNumbers")
		}
		choices[n] = true
	}
	records := make([]pg.Item, len(b.Items))
	for i, it := range b.Items {
		y := pg.Item{ID: it.ID, Position: it.Position, Result: pending}
		if it.Target != nil {
			y.Device = it.Target.DeviceId
		}
		if it.FileRow != nil {
			y.Row = it.FileRow.Number
			if it.Result == duplicate {
				it.Confirmed = choices[y.Row]
				delete(choices, y.Row)
				if !it.Confirmed {
					it.Result = skipped
					it.Reason = "DUPLICATE_NOT_CONFIRMED"
				}
			}
		}
		if b.Kind == batchLink {
			y.SameDuplicateKey = it.OldKey != "" && it.OldKey == it.Profile.DuplicateKey()
		}
		if b.Kind == batchLink && it.Result == duplicate {
			c := decisions[it.ID]
			delete(decisions, it.ID)
			it.Confirmed = c.GetConfirmDuplicate()
			if it.Difference && !c.GetConfirmDifference() {
				it.Result, it.Reason = skipped, "DIFFERENCE_NOT_CONFIRMED"
			} else if it.Duplicate && !it.Confirmed {
				it.Result, it.Reason = skipped, "DUPLICATE_NOT_CONFIRMED"
			}
		}
		y.Payload, err = json.Marshal(it)
		if err != nil {
			return false, err
		}
		records[i] = y
	}
	if len(decisions) > 0 {
		return false, invalid("confirmations")
	}
	if len(choices) > 0 {
		return false, invalid("confirmedRowNumbers")
	}
	b.Total = int32(len(b.Items))
	b.Items = nil
	metadata, err := json.Marshal(b)
	if err != nil {
		return false, err
	}
	if err = db.CreateBatch(pg.Batch{ID: id, Actor: op.Actor, Operation: op.ID, Action: op.Action, Session: x.Session, Metadata: metadata}, records); err != nil {
		return false, err
	}
	if p.PermissionCode == a.DeviceImport {
		*in.Result(ctx) = in.ModuleResult{TargetType: "device.batch", TargetID: b.ID, BatchID: b.ID, OperationID: op.ID, Category: "SECURITY", Summary: "START", Count: int64(len(records))}
	}
	return true, nil
}

func (s *Service) claim(ctx context.Context, r execution, confirmed []int32) (pg.Batch, error) {
	var chosen pg.Batch
	cursor := r.GetContinuation()
	err := in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
		in.Result(ctx).SkipAudit = true
		db := pg.From(ctx, v)
		if cursor == "" {
			created, err := s.freeze(ctx, db, p, r, confirmed)
			if err != nil || !created {
				return err
			}
		}
		b, err := db.Batch(p.Subject.ID, r.GetBatchId(), p.PermissionCode, cursor, true)
		if err != nil {
			return err
		}
		if b.Operation != r.GetOperationId() {
			return conflict("OPERATION_MISMATCH", "operationId")
		}
		if b.Session != in.SessionKey(ctx) {
			return missing()
		}
		if b.Used {
			return nil
		}
		if b.Cursor != cursor {
			return stale()
		}
		if b.Expired || b.Stopped != "" {
			return conflict("TASK_EXPIRED", "batchId")
		}
		if b.Busy {
			return stale()
		}
		chosen = b
		chosen.Cursor = uuid.NewString()
		return db.Claim(b.ID, chosen.Cursor)
	})
	return chosen, err
}

func applyExisting(ctx context.Context, db pg.Store, p in.Plan, b *batch, x item, e pg.Event) (int64, error) {
	if x.Target == nil {
		return 0, fail("INTERNAL")
	}
	if err := db.LockCatalog(); err != nil {
		return 0, err
	}
	var g pg.Group
	var err error
	if b.Kind == d.Delete {
		if err = db.LockDuplicates(x.OldKey); err != nil {
			return 0, err
		}
	}
	if transfer(b.Kind) {
		g, err = loadGroup(db, p, b.Group.ID, true)
		if err != nil {
			return 0, err
		}
		if g.Version != b.GroupVersion {
			return 0, stale()
		}
	}
	old, err := readOne(db, p, x.Target.DeviceId, true)
	if err != nil {
		return 0, err
	}
	if transfer(b.Kind) {
		if p.Reference == nil {
			return 0, fail("DEPENDENCY_UNAVAILABLE")
		}
		blocked, _, impact, err := p.Reference(a.DevicesByGroup, g.ID)
		if err != nil {
			return 0, err
		}
		if blocked {
			return 0, fail("SELF_OPERATION_FORBIDDEN")
		}
		if impact != b.Impact {
			return 0, stale()
		}
	}
	_, reason := assess(p, old, b, x.Target, false)
	switch reason {
	case "":
		if x.Result != ready {
			// A previewed skip must not become a write if membership changed.
			return 0, stale()
		}
	case "FORBIDDEN", "VERSION_CONFLICT", "SELF_OPERATION_FORBIDDEN":
		return 0, fail(reason)
	case "MEMBERSHIP_UNCHANGED":
		if x.Result == skipped {
			return old.Version, nil
		}
		return 0, stale()
	default:
		return 0, conflict(reason, "deviceId")
	}
	next, eventType, _ := d.Transition(old.Status, b.Kind, len(old.Groups) > 0 || old.Referenced, slices.Contains(old.GroupIDs(), g.ID))
	e.DeviceID = old.ID
	e.Type = eventType
	e.Reason = b.Reason
	e.Version = old.Version
	e.MembershipVersion = old.MembershipVersion
	e.Source = "BATCH"
	meta := in.Result(ctx)
	meta.Summary = e.Type
	if transfer(b.Kind) {
		if err = db.Transfer(old, g, e.ActorID, b.Kind == d.Join); err != nil {
			return 0, err
		}
		meta.Category = "AUTHORIZATION"
		meta.VersionBefore = old.MembershipVersion
		e.Group = g.GroupLabel
		e.MembershipVersion++
		meta.VersionAfter = e.MembershipVersion
	} else {
		if err = db.Transition(old, b.Kind, e.ActorID, e.ActorName, b.Reason); err != nil {
			return 0, err
		}
		meta.VersionBefore = old.Version
		e.Version++
		meta.VersionAfter = e.Version
		if b.Kind != d.Delete {
			e.Changes = []d.Change{{Field: "status", Before: old.Status, After: next}}
		}
	}
	return e.Version, db.Append(e)
}

func apply(ctx context.Context, db pg.Store, p in.Plan, b *batch, op pg.Operation, it *pg.Item) error {
	var x item
	if err := json.Unmarshal(it.Payload, &x); err != nil {
		return err
	}
	if x.ID != it.ID {
		return fail("INTERNAL")
	}
	e := event(ctx, op, it.ID)
	it.Request = e.RequestID
	it.Client = e.ClientRequestID
	meta := in.Result(ctx)
	*meta = in.ModuleResult{TargetType: a.DeviceDomain, TargetID: it.Device, OperationID: op.ID, ItemID: it.ID, BatchID: b.ID, Category: "SECURITY"}
	// Frozen exclusions consume a segment position and never become writes.
	// Route failures through the same rollback and audit path as late conflicts.
	if x.Result == failed {
		switch x.Reason {
		case "FORBIDDEN", "TARGET_NOT_FOUND", "SELF_OPERATION_FORBIDDEN", "VERSION_CONFLICT":
			return fail(x.Reason)
		case "INVALID_ARGUMENT":
			return invalid(x.Field)
		default:
			return conflict(x.Reason, x.Field)
		}
	}
	if x.Result == skipped {
		it.Result, it.Reason, it.Field = x.Result, x.Reason, x.Field
		if x.Reason == "MEMBERSHIP_UNCHANGED" {
			if _, err := applyExisting(ctx, db, p, b, x, e); err != nil {
				return err
			}
		}
		meta.SkipAudit = true
		return db.Complete(b.ID, *it)
	}
	it.Result = success
	var err error
	if b.Kind == batchLink {
		it.Version, err = saveLink(db, p, x, e)
		meta.Category = "AUTHORIZATION"
		meta.Summary = batchLink
		meta.VersionBefore = it.Version - 1
		meta.VersionAfter = it.Version
	} else if b.Kind == "IMPORT" {
		if err = db.LockCatalog(); err != nil {
			return err
		}
		o, err := resolveRow(db, x.FileRow, nil)
		if err != nil {
			return err
		}
		if o.Stamp != x.Profile.Stamp || o.TypeID != x.Profile.TypeID || o.ModelID != x.Profile.ModelID {
			return stale()
		}
		if !allowed(p, pg.Device{Creator: p.Subject.ID}) {
			return fail("FORBIDDEN")
		}
		it.Device, _, err = register(db, x.Profile, x.Matches, x.Confirmed, b.Reserved, e)
		if err != nil {
			return err
		}
		it.Version = 1
		meta.TargetID = it.Device
		meta.VersionAfter = 1
		meta.Summary = "IMPORT"
	} else {
		it.Version, err = applyExisting(ctx, db, p, b, x, e)
	}
	if err != nil {
		return err
	}
	return db.Complete(b.ID, *it)
}

// Record a failure only after the individual transaction has rolled back.
// A lost commit acknowledgment is not evidence of rollback. Re-locking the
// item lets a committed result win and never starts another attempt.
func recordFailure(ctx context.Context, b pg.Batch, x pg.Item, issue *in.Error) error {
	return in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
		in.Result(ctx).SkipAudit = true
		db := pg.From(ctx, v)
		live, err := db.Batch(p.Subject.ID, b.ID, p.PermissionCode, "", true)
		if err != nil {
			return err
		}
		if live.Cursor != b.Cursor {
			return stale()
		}
		item, err := db.Next(b.ID)
		if err != nil {
			return err
		}
		if item == nil || item.ID != x.ID {
			return nil
		}
		x.Result = failed
		x.Reason = issue.Reason
		x.Field = issue.Field
		if issue.DetailCode != "" {
			x.Reason = issue.DetailCode
		}
		if x.Reason == "OUTCOME_UNKNOWN" {
			x.Result = unknown
		}
		if x.Row > 0 {
			x.Device = ""
		}
		x.Version = 0
		return db.Complete(b.ID, x)
	})
}

func process(ctx context.Context, b pg.Batch) (*pb.BatchResult, error) {
	var final *pb.BatchResult
	var metadata batch
	if err := json.Unmarshal(b.Metadata, &metadata); err != nil {
		return nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	stop := ""
	deadline := time.Now().Add(3500 * time.Millisecond)
	if t, ok := ctx.Deadline(); ok && t.Add(-600*time.Millisecond).Before(deadline) {
		deadline = t.Add(-600 * time.Millisecond)
	}
	for i := 0; i < 20 && time.Now().Before(deadline); i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var item *pg.Item
		err := in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
			in.Result(ctx).SkipAudit = true
			db := pg.From(ctx, v)
			live, err := db.Batch(p.Subject.ID, b.ID, p.PermissionCode, "", true)
			if err != nil {
				return err
			}
			if b.Cursor != live.Cursor || live.Session != in.SessionKey(ctx) {
				return stale()
			}
			if live.Expired {
				stop = "TASK_EXPIRED"
				return nil
			}
			fixed := sourceBound(p, metadata.Access)
			if len(fixed.Branches) == 0 {
				stop = "FORBIDDEN"
				return nil
			}
			item, err = db.Next(b.ID)
			if err != nil || item == nil {
				return err
			}
			if err = apply(ctx, db, fixed, &metadata, pg.Operation{ID: b.Operation, Actor: b.Actor, Batch: b.ID}, item); err != nil {
				return err
			}
			// Deleting the last object in an ID-limited grant can remove the
			// permission itself. Capture the minimal committed result in this view
			// instead of making another request that would now be denied.
			if b.Action == a.DeviceDelete && item.Position == metadata.Total {
				if err = db.Release(b, ""); err != nil {
					return err
				}
				final, err = results(ctx, db, p, b.ID, b.Action, page{1, 20}, "")
				return err
			}
			return nil
		})
		if err != nil {
			var issue *in.Error
			final = nil
			if item == nil || !errors.As(err, &issue) || ctx.Err() != nil {
				return nil, err
			}
			if err = recordFailure(ctx, b, *item, issue); err != nil {
				return nil, err
			}
			if issue.Reason == "OUTCOME_UNKNOWN" || issue.Reason == "DEPENDENCY_UNAVAILABLE" {
				stop = issue.Reason
				break
			}
		}
		if final != nil {
			return final, nil
		}
		if item == nil {
			break
		}
	}
	return nil, in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
		db := pg.From(ctx, v)
		in.Result(ctx).SkipAudit = true
		if err := db.Release(b, stop); err != nil {
			return err
		}
		if b.Action == a.DeviceImport {
			counts, err := db.Counts(b.ID)
			if err != nil {
				return err
			}
			if counts[pending] == 0 || stop != "" {
				*in.Result(ctx) = in.ModuleResult{TargetType: "device.batch", TargetID: b.ID, BatchID: b.ID, OperationID: b.Operation, Category: "SECURITY", Summary: "COMPLETE", Count: int64(counts[success])}
			}
		}
		return nil
	})
}
func (s *Service) run(ctx context.Context, r execution, confirmed []int32) (*pb.BatchResult, error) {
	if !valid(r.GetOperationId()) {
		return nil, invalid("operationId")
	}
	if !valid(r.GetBatchId()) {
		return nil, invalid("batchId")
	}
	msg := r.ProtoReflect()
	fields := msg.Descriptor().Fields()
	initial := msg.Has(fields.ByName("preview_token"))
	continuing := msg.Has(fields.ByName("continuation"))
	if initial == continuing || continuing && (!valid(r.GetContinuation()) || len(confirmed) > 0) {
		return nil, invalid("continuation")
	}
	if initial && !valid(r.GetPreviewToken()) {
		return nil, invalid("previewToken")
	}
	confirmed = slices.Clone(confirmed)
	slices.Sort(confirmed)
	b, err := s.claim(ctx, r, confirmed)
	if err != nil {
		return nil, err
	}
	var out *pb.BatchResult
	if b.ID != "" {
		if out, err = process(ctx, b); err != nil || out != nil {
			return out, err
		}
	}
	err = in.RunModule(ctx, false, func(v in.View, p in.Plan) error {
		var err error
		out, err = results(ctx, pg.From(ctx, v), p, r.GetBatchId(), p.PermissionCode, page{1, 20}, "")
		return err
	})
	return out, err
}

func (s *Service) EnableDevices(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	result, err := s.run(ctx, m.(*pb.EnableDevicesRequest), nil)
	return &pb.EnableDevicesResponse{Batch: result}, err
}
func (s *Service) DisableDevices(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	result, err := s.run(ctx, m.(*pb.DisableDevicesRequest), nil)
	return &pb.DisableDevicesResponse{Batch: result}, err
}
func (s *Service) RetireDevices(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	result, err := s.run(ctx, m.(*pb.RetireDevicesRequest), nil)
	return &pb.RetireDevicesResponse{Batch: result}, err
}
func (s *Service) DeleteDevices(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	result, err := s.run(ctx, m.(*pb.DeleteDevicesRequest), nil)
	return &pb.DeleteDevicesResponse{Batch: result}, err
}
func (s *Service) ChangeMembership(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	result, err := s.run(ctx, m.(*pb.ChangeMembershipRequest), nil)
	return &pb.ChangeMembershipResponse{Batch: result}, err
}
func (s *Service) ImportDevices(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ImportDevicesRequest)
	result, err := s.run(ctx, r, r.ConfirmedRowNumbers)
	return &pb.ImportDevicesResponse{Batch: result}, err
}
