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
 batch_id,item_id,operation_id,request_id,client_request_id,result_code,result_name,result_status,catalog_stamp)
 SELECT d.id,$2,$3,$4,nullif($5,''),$6,nullif($7,'')::uuid,nullif($8,''),$9,$10,$11,
        nullif($12,'')::uuid,nullif($13,'')::uuid,$14,$15,$16,
        CASE WHEN $13<>'' AND d.deleted_at IS NULL THEN d.device_code END,
        CASE WHEN $13<>'' AND d.deleted_at IS NULL THEN d.name END,
        CASE WHEN $13<>'' AND d.deleted_at IS NULL THEN d.status END,d.catalog_stamp
 FROM device_projection d WHERE d.id=$1 AND d.version=$10 AND d.membership_version=$11`,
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
 AND version=$4 AND membership_version=$5 AND catalog_stamp=$6)`, x.ID, op.Actor, op.ID, x.Version, x.MembershipVersion, x.Stamp).Scan(&ok)
	return ok, err
}
func (s Store) History(q Query, limit, offset int) ([]Event, int64, error) {
	from := ` FROM (
 SELECT id,device_id,seq,event_type,occurred_at,actor_id,actor_name,reason,source,group_id,group_name,changes,version,batch_id,item_id,operation_id,request_id
 FROM device_events
 UNION ALL
 SELECT c.id,l.device_id,c.seq,CASE WHEN c.model_id IS NULL THEN 'TYPE_CHANGED' ELSE 'MODEL_CHANGED' END,
    c.occurred_at,c.actor_id,c.actor_name,c.reason,CASE WHEN c.model_id IS NULL THEN 'TYPE' ELSE 'MODEL' END,
    NULL::uuid,NULL::text,projected.changes,c.version,c.batch_id,c.item_id,c.operation_id,c.request_id
 FROM device_link_intervals l JOIN device_catalog_impacts i ON
    (i.model_id=l.model_id OR (l.model_id IS NULL AND i.type_id=l.type_id))
 JOIN device_catalog_events c ON i.event_id=c.id AND c.seq>l.started_seq AND (l.ended_seq IS NULL OR c.seq<l.ended_seq)
 JOIN LATERAL (
   SELECT jsonb_agg(CASE diff->>'Field'
      WHEN 'path' THEN jsonb_build_object('Field','typePath',
        'Before',concat_ws(' / ',diff->>'Before',nullif(array_to_string(i.suffix,' / '),'')),
        'After',concat_ws(' / ',diff->>'After',nullif(array_to_string(i.suffix,' / '),'')))
      WHEN 'name' THEN diff || jsonb_build_object('Field','modelName')
      WHEN 'code' THEN diff || jsonb_build_object('Field','modelCode')
      ELSE diff END ORDER BY ord) AS changes
   FROM jsonb_array_elements(c.changes) WITH ORDINALITY AS ch(diff,ord)
   WHERE diff->>'Field'='path' OR (c.model_id IS NOT NULL AND diff->>'Field' IN
     ('code','name','manufacturer','vendorModel','hardwareVersion'))
 ) projected ON projected.changes IS NOT NULL
 ) history WHERE TRUE` + q.where()
	var total int64
	if err := s.row("SELECT count(*)"+from, q.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.rows(`SELECT id,event_type,occurred_at,actor_id,actor_name,coalesce(reason,''),source,coalesce((SELECT g.id::text FROM device_groups g WHERE g.id=group_id AND g.deleted_at IS NULL),''),
 coalesce(group_name,''),changes,version,coalesce(batch_id::text,''),coalesce(item_id::text,''),operation_id,request_id`+from+
		" ORDER BY seq DESC,id LIMIT "+q.Arg(limit)+" OFFSET "+q.Arg(offset), q.args...)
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
