package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Batch struct {
	ID, Actor, Session, Operation, Action, Cursor, Stopped string
	Metadata                                               []byte
	Expired, Busy, Used                                    bool
}

// ItemSnapshot holds only the immutable result of a successful operation.
// It is projected from the matching event, independently of current access.
type ItemSnapshot struct {
	Code, Name, Status, Group, Event, CatalogStamp string
	MembershipVersion                              int64
}

type Item struct {
	SameDuplicateKey                               bool
	Snapshot                                       ItemSnapshot `json:"-"`
	ID                                             string
	Position, Row                                  int32
	Payload                                        []byte
	Result, Reason, Field, Device, Request, Client string
	Version                                        int64
}

func (s Store) CreateBatch(x Batch, items []Item) error {
	if err := s.one(`INSERT INTO device_batches(batch_id,actor_id,operation_id,action,session_digest,expires_at,metadata)
 VALUES($1,$2,$3,$4,$5,clock_timestamp()+interval '30 minutes',$6)`, x.ID, x.Actor, x.Operation, x.Action, x.Session, x.Metadata); err != nil {
		return err
	}
	// A single insert binds the full frozen selection without taking per-item
	// round trips, including rows the operator cannot apply.
	data, err := json.Marshal(items)
	if err != nil {
		return err
	}
	r, err := s.tx.ExecContext(s.ctx, `INSERT INTO device_batch_items(batch_id,item_id,position,row_number,payload,result,reason_code,field,device_id,same_duplicate_key)
 SELECT $1,"ID","Position",nullif("Row",0),decode("Payload",'base64'),"Result",nullif("Reason",''),nullif("Field",''),nullif("Device",'')::uuid,"SameDuplicateKey"
 FROM jsonb_to_recordset($2::jsonb) AS i("ID" uuid,"Position" int,"Row" int,"Payload" text,"Result" text,"Reason" text,"Field" text,"Device" text,"SameDuplicateKey" boolean)`, x.ID, data)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if int(n) != len(items) {
		return errors.New("incomplete batch")
	}
	return nil
}
func (s Store) Batch(actor, id, action, cursor string, lock bool) (Batch, error) {
	var b Batch
	suffix := ""
	if lock {
		suffix = " FOR UPDATE"
	}
	err := s.row(`SELECT batch_id,actor_id,operation_id,action,session_digest,metadata,coalesce(cursor_id::text,''),
 coalesce(stop_reason,''),expires_at<=clock_timestamp(),coalesce(busy_until>clock_timestamp(),false),
 coalesce(nullif($4,'')::uuid=ANY(previous_ids),false) FROM device_batches
 WHERE actor_id=$1 AND batch_id=$2 AND action=$3`+suffix, actor, id, action, cursor).Scan(&b.ID, &b.Actor, &b.Operation,
		&b.Action, &b.Session, &b.Metadata, &b.Cursor, &b.Stopped, &b.Expired, &b.Busy, &b.Used)
	if err == sql.ErrNoRows {
		return b, &in.Error{Reason: "TARGET_NOT_FOUND"}
	}
	return b, err
}

// Claim one segment in a committed transaction before dispatch. A repeated
// credential cannot consume the next segment, including after a network loss.
func (s Store) Claim(id, next string) error {
	return s.one(`UPDATE device_batches SET previous_ids=CASE WHEN cursor_id IS NULL THEN previous_ids
 ELSE array_append(previous_ids,cursor_id) END,cursor_id=$2,busy_until=clock_timestamp()+interval '8 seconds'
 WHERE batch_id=$1 AND expires_at>clock_timestamp() AND stop_reason IS NULL`, id, next)
}
func (s Store) Release(b Batch, reason string) error {
	var remaining bool
	if err := s.row("SELECT EXISTS(SELECT 1 FROM device_batch_items WHERE batch_id=$1 AND result='PENDING')", b.ID).Scan(&remaining); err != nil {
		return err
	}
	outcome := "PROCESSING"
	if reason != "" {
		outcome = "STOPPED"
	} else if !remaining {
		outcome = "COMPLETED"
	}
	if err := s.one(`UPDATE device_batches SET busy_until=NULL,stop_reason=nullif($3,'') WHERE batch_id=$1 AND cursor_id=$2`,
		b.ID, b.Cursor, reason); err != nil {
		return err
	}
	return s.one("UPDATE device_operations SET outcome=$2 WHERE batch_id=$1", b.ID, outcome)
}

func (s Store) Next(id string) (*Item, error) {
	var x Item
	err := s.row(`SELECT item_id,position,coalesce(row_number,0),payload,coalesce(device_id::text,'')
 FROM device_batch_items WHERE batch_id=$1 AND result='PENDING' ORDER BY position LIMIT 1 FOR UPDATE`, id).
		Scan(&x.ID, &x.Position, &x.Row, &x.Payload, &x.Device)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &x, err
}
func (s Store) Complete(id string, x Item) error {
	return s.one(`UPDATE device_batch_items SET result=$3,reason_code=nullif($4,''),field=nullif($5,''),
 request_id=$6,client_request_id=$7,device_id=nullif($8,'')::uuid,version=nullif($9::bigint,0),
 payload=CASE WHEN $3='FAILED' THEN payload ELSE NULL END
 WHERE batch_id=$1 AND item_id=$2 AND result='PENDING'`, id, x.ID, x.Result, x.Reason, x.Field, x.Request, x.Client, x.Device, x.Version)
}
func (s Store) Counts(id string) (map[string]int32, error) {
	rows, err := s.rows("SELECT result,count(*) FROM device_batch_items WHERE batch_id=$1 GROUP BY result", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	counts := map[string]int32{}
	for rows.Next() {
		var result string
		var total int32
		if err = rows.Scan(&result, &total); err != nil {
			return nil, err
		}
		counts[result] = total
	}
	return counts, rows.Err()
}
func (s Store) Items(id, result string, limit, offset int, payload bool) ([]Item, error) {
	rows, err := s.rows(`SELECT i.item_id,i.position,coalesce(i.row_number,0),i.result,coalesce(i.reason_code,''),coalesce(i.field,''),
 coalesce(i.device_id::text,''),coalesce(i.request_id::text,''),coalesce(i.version,0),
 CASE WHEN $5 AND b.confirmed_at+interval '24 hours'>clock_timestamp() THEN i.payload END,
 coalesce(e.result_code,''),coalesce(e.result_name,''),coalesce(e.result_status,''),
 coalesce(e.membership_version,0),coalesce(e.group_id::text,''),coalesce(e.event_type,''),coalesce(e.catalog_stamp,'')
 FROM device_batch_items i JOIN device_batches b USING(batch_id)
 LEFT JOIN device_events e ON i.result='SUCCESS' AND e.batch_id=i.batch_id AND e.item_id=i.item_id
   AND e.device_id=i.device_id AND e.version=i.version AND e.operation_id=b.operation_id AND e.actor_id=b.actor_id
 WHERE i.batch_id=$1 AND ($2='' OR i.result=$2) ORDER BY i.position LIMIT $3 OFFSET $4`, id, result, limit, offset, payload)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var x Item
		if err = rows.Scan(&x.ID, &x.Position, &x.Row, &x.Result, &x.Reason, &x.Field, &x.Device, &x.Request, &x.Version, &x.Payload,
			&x.Snapshot.Code, &x.Snapshot.Name, &x.Snapshot.Status, &x.Snapshot.MembershipVersion, &x.Snapshot.Group, &x.Snapshot.Event, &x.Snapshot.CatalogStamp); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// Only temporary input expires. Operation identifiers and event references
// remain usable for deduplication and troubleshooting.
func Cleanup(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `WITH expired_drafts AS (DELETE FROM device_split_drafts WHERE expires_at<=clock_timestamp()), expired AS (
  UPDATE device_batches SET metadata=NULL,cursor_id=NULL,previous_ids=ARRAY[]::uuid[],busy_until=NULL
   WHERE metadata IS NOT NULL AND confirmed_at+interval '24 hours'<=clock_timestamp() RETURNING batch_id
 )
 UPDATE device_batch_items SET payload=NULL WHERE payload IS NOT NULL AND batch_id IN(SELECT batch_id FROM expired)`)
	return err
}
