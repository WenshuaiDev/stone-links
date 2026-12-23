package application

import (
	"context"
	"encoding/json"
	"slices"

	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// A historical success is a receipt for the committed change. Check both
// current read access and the original action before disclosing its label.
// Reusing a successful import for group selection needs fresh versions, so
// expose those separately, never in the receipt's version or status fields.
func mayReadReceipt(p in.Plan, x pg.Device, snapshot pg.ItemSnapshot) bool {
	if p.PermissionCode == a.MembershipManage {
		return scope.Transfer(p, x.ID, x.Creator, x.GroupIDs(), snapshot.Group, snapshot.Event == d.Join)
	}
	return allowed(p, x)
}
func results(ctx context.Context, db pg.Store, p in.Plan, id, action string, pgno page, filter string) (*pb.BatchResult, error) {
	if !valid(id) {
		return nil, invalid("batchId")
	}
	if !slices.Contains([]string{"", failed, success, skipped, pending, unknown}, filter) {
		return nil, invalid("result")
	}
	b, err := db.Batch(p.Subject.ID, id, action, "", false)
	if err != nil {
		return nil, err
	}
	counts, err := db.Counts(id)
	if err != nil {
		return nil, err
	}
	total := int32(0)
	for _, count := range counts {
		total += count
	}
	out := &pb.BatchResult{BatchId: id, OperationId: b.Operation, Action: action, Page: pgno.number, PageSize: pgno.size,
		Counts: &pb.Counts{Total: total, Failed: counts[failed], Success: counts[success], Skipped: counts[skipped], Pending: counts[pending], Unknown: counts[unknown]},
		Status: "COMPLETED"}
	current := plan(p, action)
	if counts[pending] > 0 {
		out.Status = "STOPPED"
		switch {
		case b.Stopped != "":
			out.Message = message(b.Stopped)
		case b.Expired:
			out.Message = message("TASK_EXPIRED")
		case b.Session != in.SessionKey(ctx):
			out.Message = message("SESSION_INVALID")
		case len(current.Branches) == 0:
			out.Message = message("FORBIDDEN")
		default:
			var data batch
			if err = json.Unmarshal(b.Metadata, &data); err != nil {
				return nil, err
			}
			if len(sourceBound(current, data.Access).Branches) == 0 {
				out.Message = message("FORBIDDEN")
			} else {
				out.Status = "PROCESSING"
				if !b.Busy {
					out.Continuation = nonempty(b.Cursor)
				}
			}
		}
	}
	items, err := db.Items(id, filter, int(pgno.size), pgno.offset(), false)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, it := range items {
		if it.Device != "" {
			ids = append(ids, it.Device)
		}
	}
	visible, err := deviceMap(db, p, ids)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		r := &pb.ItemResult{ItemId: it.ID, Position: it.Position, Result: it.Result, ReasonCode: nonempty(it.Reason), Field: nonempty(it.Field), Message: message(it.Reason), RequestId: nonempty(it.Request)}
		if it.Row > 0 {
			r.RowNumber = &it.Row
		}
		if it.Device != "" {
			x, ok := visible[it.Device]
			switch {
			case !ok || it.Result == success && !mayReadReceipt(current, x, it.Snapshot):
				r.ReasonCode = pointer("TARGET_NOT_FOUND")
				r.Message = message("TARGET_NOT_FOUND")
				r.Field = nil
			case it.Result == success:
				snap := it.Snapshot
				if snap.Code == "" || snap.Name == "" || snap.MembershipVersion < 1 || status(snap.Status) == 0 {
					return nil, fail("DEPENDENCY_UNAVAILABLE")
				}
				r.DeviceId = &it.Device
				r.DeviceCode = &snap.Code
				r.Name = &snap.Name
				r.Status = pointer(status(snap.Status))
				r.Version = &it.Version
				r.MembershipVersion = &snap.MembershipVersion
				r.Current = label(x)
				// An ancestor or model edit changes labels without advancing
				// the device version. Preserve only the event receipt in that case.
				if x.Version == it.Version && x.Stamp == snap.CatalogStamp {
					r.ModelId = nonempty(x.ModelID)
					r.EffectiveType = effective(x.Profile)
					r.ModelSummary = summary(x.Profile)
					r.CatalogStamp = x.Stamp
				}
			default:
				summarize(r, x)
			}
		}
		out.Items = append(out.Items, r)
	}
	return out, nil
}

func (s *Service) GetMembershipResult(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.GetMembershipResultRequest)
	pgno, err := pagination(r)
	if err != nil {
		return nil, err
	}
	b, err := results(ctx, pg.From(ctx, v), p, r.BatchId, a.MembershipManage, pgno, r.GetResult())
	return &pb.GetMembershipResultResponse{Batch: b}, err
}
func (s *Service) GetImportResult(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.GetImportResultRequest)
	pgno, err := pagination(r)
	if err != nil {
		return nil, err
	}
	b, err := results(ctx, pg.From(ctx, v), p, r.BatchId, a.DeviceImport, pgno, r.GetResult())
	return &pb.GetImportResultResponse{Batch: b}, err
}
