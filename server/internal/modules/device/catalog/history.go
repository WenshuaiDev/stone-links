package catalog

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type historyRequest interface {
	pager
	GetAction() string
	GetFrom() *timestamppb.Timestamp
	GetUntil() *timestamppb.Timestamp
}

func (t transaction) history(id string, models bool, r historyRequest) ([]*pb.Event, int64, error) {
	page, err := pagination(r)
	if err != nil {
		return nil, 0, err
	}
	var q filter
	key, table := "type_id", "device_types"
	if models {
		key, table = "model_id", "device_models"
	}
	var exists bool
	if err = t.row("SELECT EXISTS(SELECT FROM "+table+" WHERE id=$1)", id).Scan(&exists); err != nil {
		return nil, 0, err
	}
	if !exists {
		return nil, 0, missing()
	}
	events := `SELECT id,event_type,occurred_at,actor_id,actor_name,coalesce(reason,'') AS reason,changes,request_id,operation_id,version,batch_id,item_id,
  CASE WHEN parent_id IS NOT NULL THEN 'SPLIT' ELSE 'CATALOG' END AS source FROM device_catalog_events WHERE ` + key + "=" + q.bind(id)
	if models {
		// First use is a model fact. Its event must not identify the device, its
		// operator or the group, even if the current reader can see some devices.
		events += ` UNION ALL SELECT e.id,'FIRST_USE',u.first_used_at,NULL::uuid,'','',
      '[{"Field":"codeLocked","Before":"false","After":"true"}]'::jsonb,
      e.request_id,u.operation_id,coalesce((SELECT c.version FROM device_catalog_events c
      WHERE c.model_id=u.model_id AND c.seq<e.seq ORDER BY seq DESC LIMIT 1),1),NULL::uuid,NULL::uuid,'FIRST_USE'
      FROM device_model_first_use u JOIN device_events e ON e.id=u.event_id WHERE u.model_id=$1
      UNION ALL SELECT e.id,'CAPABILITY',e.recorded_at,e.actor_id,e.actor_name,coalesce(e.reason,''),
        jsonb_build_array(jsonb_build_object('Field','capabilityRevision','Before',(e.version-1)::text,'After',e.version::text))
        || coalesce(r.data->'changes','[]'::jsonb),
        e.request_id,e.operation_id,e.version,NULL::uuid,NULL::uuid,'CAPABILITY'
      FROM device_acquisition_events e
      JOIN LATERAL (SELECT data FROM device_acquisition_rows WHERE event_id=e.id ORDER BY row_number LIMIT 1) r ON true
      WHERE e.target_id=$1 AND e.action='device.model.manage_capability'`
	}
	if r.GetAction() != "" {
		q.add("event_type=" + q.bind(strings.ToUpper(r.GetAction())))
	}
	from, until := r.GetFrom(), r.GetUntil()
	if from != nil && until != nil && !until.AsTime().After(from.AsTime()) {
		return nil, 0, invalid("until")
	}
	if from != nil {
		q.add("occurred_at>=" + q.bind(from.AsTime()))
	}
	if until != nil {
		q.add("occurred_at<" + q.bind(until.AsTime()))
	}
	clause := " FROM (" + events + ") history" + q.sql()
	var total int64
	if err = t.row("SELECT count(*)"+clause, q.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := t.rows("SELECT *"+clause+" ORDER BY occurred_at DESC,id DESC"+page.suffix(), q.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var items []*pb.Event
	for rows.Next() {
		x := &pb.Event{Actor: &pb.Actor{}}
		var at time.Time
		var actor *string
		var data []byte
		err = rows.Scan(&x.EventId, &x.EventType, &at, &actor, &x.Actor.DisplayName, &x.Reason, &data, &x.RequestId, &x.OperationId, &x.Version, &x.BatchId, &x.ItemId, &x.Source)
		if err != nil {
			return nil, 0, err
		}
		if actor != nil {
			x.Actor.Id = *actor
		} else {
			x.Actor = nil
		}
		x.OccurredAt = timestamppb.New(at)
		var changes []d.Change
		if err = json.Unmarshal(data, &changes); err != nil {
			return nil, 0, err
		}
		for _, c := range changes {
			x.Changes = append(x.Changes, &pb.Difference{Field: c.Field, Before: c.Before, After: c.After})
		}
		items = append(items, x)
	}
	return items, total, rows.Err()
}
func (s *Service) ListTypeEvents(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ListTypeEventsRequest)
	items, n, err := borrow(ctx, v, p).history(r.TypeId, false, r)
	return &pb.ListTypeEventsResponse{Items: items, Total: n}, err
}
func (s *Service) ListModelEvents(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.ListModelEventsRequest)
	items, n, err := borrow(ctx, v, p).history(r.ModelId, true, r)
	return &pb.ListModelEventsResponse{Items: items, Total: n}, err
}

func (t transaction) operation(id, prefix string) (*pg.Operation, error) {
	op, err := t.Find(t.actor(), id)
	if err != nil {
		return nil, err
	}
	if op == nil || op.Action == a.CapabilityManage || !strings.HasPrefix(op.Action, prefix) || !t.has(op.Action) {
		return nil, missing()
	}
	return op, nil
}
func (t transaction) splitResults(id string) ([]*pb.SplitChildResult, error) {
	rows, err := t.rows(`SELECT child_key,type_id FROM device_catalog_events WHERE actor_id=$1 AND operation_id=$2
   AND child_key IS NOT NULL AND type_id IS NOT NULL ORDER BY child_key`, t.actor(), id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var children []*pb.SplitChildResult
	for rows.Next() {
		c := new(pb.SplitChildResult)
		if err = rows.Scan(&c.ChildKey, &c.TypeId); err != nil {
			return nil, err
		}
		children = append(children, c)
	}
	return children, rows.Err()
}
func (s *Service) GetTypeOperation(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	op, err := t.operation(msg.(*pb.GetTypeOperationRequest).OperationId, "device.type.")
	if err != nil {
		return nil, err
	}
	out := &pb.GetTypeOperationResponse{Receipt: receipt(*op)}
	if op.Action == a.TypeSplit {
		out.Children, err = t.splitResults(op.ID)
	}
	return out, err
}
func (s *Service) GetModelOperation(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	t := borrow(ctx, v, p)
	r := msg.(*pb.GetModelOperationRequest)
	page, err := pagination(r)
	if err != nil {
		return nil, err
	}
	op, err := t.operation(r.OperationId, "device.model.")
	if err != nil {
		return nil, err
	}
	if r.BatchId != nil && op.Batch != *r.BatchId {
		return nil, missing()
	}
	out := new(pb.GetModelOperationResponse)
	if op.Batch == "" {
		out.Receipt = receipt(*op)
	} else {
		out.Batch, err = t.results(op.Batch, op.Action, page)
	}
	return out, err
}
