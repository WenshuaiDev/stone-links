package postgres

import (
	"encoding/json"
	"time"

	d "stone-links/server/internal/modules/device/domain"
)

type Event struct {
	ID, DeviceID, Type, ActorID, ActorName, Reason, Source   string
	At                                                       time.Time
	Group                                                    GroupLabel
	Changes                                                  []d.Change
	Version, MembershipVersion                               int64
	BatchID, ItemID, OperationID, RequestID, ClientRequestID string
}

func (s Store) Append(e Event) error {
	diff, err := json.Marshal(e.Changes)
	if err != nil {
		return err
	}
	return s.one(`INSERT INTO device_events
 (device_id,event_type,actor_id,actor_name,reason,source,group_id,group_name,changes,version,membership_version,
 batch_id,item_id,operation_id,request_id,client_request_id,result_code,result_name,result_status)
 SELECT d.id,$2,$3,$4,nullif($5,''),$6,nullif($7,'')::uuid,nullif($8,''),$9,$10,$11,
        nullif($12,'')::uuid,nullif($13,'')::uuid,$14,$15,$16,
        CASE WHEN $13<>'' AND d.deleted_at IS NULL THEN d.device_code END,
        CASE WHEN $13<>'' AND d.deleted_at IS NULL THEN d.name END,
        CASE WHEN $13<>'' AND d.deleted_at IS NULL THEN d.status END
 FROM devices d WHERE d.id=$1 AND d.version=$10 AND d.membership_version=$11`,
		e.DeviceID, e.Type, e.ActorID, e.ActorName, e.Reason, e.Source, e.Group.ID, e.Group.Name, diff, e.Version, e.MembershipVersion,
		e.BatchID, e.ItemID, e.OperationID, e.RequestID, e.ClientRequestID)
}

// A registration or edit replay may include the device row only while both
// the profile and membership still match the committed event.
func (s Store) Unchanged(op Operation, x Device) (bool, error) {
	if x.Version != op.Version {
		return false, nil
	}
	var ok bool
	err := s.row(`SELECT EXISTS(SELECT 1 FROM device_events
 WHERE device_id=$1 AND actor_id=$2 AND operation_id=$3 AND batch_id IS NULL
 AND version=$4 AND membership_version=$5)`, x.ID, op.Actor, op.ID, x.Version, x.MembershipVersion).Scan(&ok)
	return ok, err
}
func (s Store) History(q Query, limit, offset int) ([]Event, int64, error) {
	from := " FROM device_events WHERE TRUE" + q.where()
	var total int64
	if err := s.row("SELECT count(*)"+from, q.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.rows(`SELECT id,event_type,occurred_at,actor_id,actor_name,coalesce(reason,''),source,coalesce((SELECT g.id::text FROM device_groups g WHERE g.id=group_id AND g.deleted_at IS NULL),''),
 coalesce(group_name,''),changes,version,coalesce(batch_id::text,''),coalesce(item_id::text,''),operation_id,request_id`+from+
		" ORDER BY occurred_at DESC,id LIMIT "+q.Arg(limit)+" OFFSET "+q.Arg(offset), q.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var diff []byte
		if err = rows.Scan(&e.ID, &e.Type, &e.At, &e.ActorID, &e.ActorName, &e.Reason, &e.Source, &e.Group.ID, &e.Group.Name,
			&diff, &e.Version, &e.BatchID, &e.ItemID, &e.OperationID, &e.RequestID); err != nil {
			return nil, 0, err
		}
		if err = json.Unmarshal(diff, &e.Changes); err != nil {
			return nil, 0, err
		}
		out = append(out, e)
	}
	return out, total, rows.Err()
}
