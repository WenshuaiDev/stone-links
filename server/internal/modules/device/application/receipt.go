package application

import (
	"context"
	"errors"
	"slices"

	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func begin(ctx context.Context, db pg.Store, p in.Plan, id, token, batch string, input any) (pg.Operation, bool, error) {
	if !valid(id) {
		return pg.Operation{}, false, invalid("operationId")
	}
	m := in.AuditFrom(ctx)
	op := pg.Operation{Actor: p.Subject.ID, ID: id, Action: p.PermissionCode, Input: fingerprint(input),
		Request: m.RequestID, Client: m.ClientRequestID, Batch: batch}
	if token != "" {
		op.Preview = digest([]byte(token))
	}
	*in.Result(ctx) = in.ModuleResult{OperationID: id, BatchID: batch, SkipAudit: true}
	old, err := db.Start(op)
	if old != nil {
		return *old, true, nil
	}
	return op, false, err
}

func receipt(op pg.Operation) *pb.Receipt {
	result := &pb.Receipt{OperationId: op.ID, Outcome: op.Outcome, RequestId: op.Request, ClientRequestId: nonempty(op.Client), BatchId: nonempty(op.Batch)}
	if op.Target != "" {
		result.TargetId = &op.Target
		result.Version = &op.Version
	}
	return result
}

func conclude(ctx context.Context, db pg.Store, op pg.Operation, id string, version int64, kind, summary string) (*pb.Receipt, error) {
	op.Target = id
	op.Version = version
	op.Outcome = "SUCCESS"
	if err := db.Finish(op); err != nil {
		return nil, err
	}
	cat := "SECURITY"
	if op.Action == a.GroupDelete || op.Action == a.BindModel || op.Action == a.ReplaceModel || op.Action == a.UnbindModel {
		cat = "AUTHORIZATION"
	}
	*in.Result(ctx) = in.ModuleResult{OperationID: op.ID, TargetID: id, TargetType: kind, Summary: summary, Category: cat,
		VersionBefore: version - 1, VersionAfter: version}
	return receipt(op), nil
}

func concealed(err error) bool {
	var problem *in.Error
	return errors.As(err, &problem) && problem.Reason == "TARGET_NOT_FOUND"
}
func find(db pg.Store, p in.Plan, id string, actions ...string) (*pg.Operation, error) {
	if !valid(id) {
		return nil, invalid("operationId")
	}
	x, err := db.Find(p.Subject.ID, id)
	if err != nil {
		return nil, err
	}
	if x == nil || !slices.Contains(actions, x.Action) {
		return nil, missing()
	}
	return x, nil
}
func operationReceipt(db pg.Store, p in.Plan, op pg.Operation) (*pb.Receipt, error) {
	if op.Target != "" {
		switch op.Action {
		case a.GroupCreate:
			// The creator may retain the ID of the empty group it created, but
			// never its current members, name, description or other profile fields.
			if p.PermissionCode != a.GroupCreate {
				op.Target = ""
			}
		case a.GroupUpdate, a.GroupDelete:
			g, err := loadGroup(db, plan(p, a.GroupRead), op.Target, false)
			if err != nil && !concealed(err) {
				return nil, err
			}
			if err != nil || !scope.Matches(plan(p, op.Action), g.ID, "", nil) {
				op.Target = ""
			}
		default:
			x, err := readOne(db, p, op.Target, false)
			if err != nil && !concealed(err) {
				return nil, err
			}
			if err != nil || !allowed(plan(p, op.Action), x) {
				op.Target = ""
			}
		}
	}
	return receipt(op), nil
}

func (s *Service) GetDeviceOperation(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.GetDeviceOperationRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	db := pg.From(ctx, v)
	op, err := find(db, p, r.OperationId, a.DeviceCreate, a.DeviceUpdate, a.DeviceEnable, a.DeviceDisable, a.DeviceRetire, a.DeviceDelete, a.BindModel, a.ReplaceModel, a.UnbindModel)
	if err != nil {
		return nil, err
	}
	if op.Batch != "" {
		result, err := results(ctx, db, p, op.Batch, op.Action, page, r.GetResult())
		return &pb.GetDeviceOperationResponse{Batch: result}, err
	}
	rec, err := operationReceipt(db, p, *op)
	return &pb.GetDeviceOperationResponse{Receipt: rec}, err
}

func (s *Service) GetGroupOperation(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	db := pg.From(ctx, v)
	op, err := find(db, p, msg.(*pb.GetGroupOperationRequest).OperationId, a.GroupUpdate, a.GroupDelete)
	if err != nil {
		return nil, err
	}
	rec, err := operationReceipt(db, p, *op)
	return &pb.GetGroupOperationResponse{Receipt: rec}, err
}
func (s *Service) GetGroupCreation(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	db := pg.From(ctx, v)
	op, err := find(db, p, msg.(*pb.GetGroupCreationRequest).OperationId, a.GroupCreate)
	if err != nil {
		return nil, err
	}
	rec, err := operationReceipt(db, p, *op)
	return &pb.GetGroupCreationResponse{Receipt: rec}, err
}
