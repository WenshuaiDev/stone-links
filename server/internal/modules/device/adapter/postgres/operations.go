package postgres

import (
	"database/sql"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Operation struct {
	Actor, ID, Action, Input, Preview, Request, Client, Batch, Target, Outcome string
	Version                                                                    int64
}

func (s Store) Find(actor, id string) (*Operation, error) {
	var x Operation
	err := s.row(`SELECT actor_id,operation_id,action,input_digest,coalesce(preview_digest,''),request_id,client_request_id,
 coalesce(batch_id::text,''),coalesce(target_id::text,''),coalesce(version,0),outcome FROM device_operations
 WHERE actor_id=$1 AND operation_id=$2`, actor, id).Scan(&x.Actor, &x.ID, &x.Action, &x.Input, &x.Preview, &x.Request, &x.Client,
		&x.Batch, &x.Target, &x.Version, &x.Outcome)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &x, nil
}

func (s Store) Start(x Operation) (*Operation, error) {
	if err := s.Lock("operation:" + x.Actor + ":" + x.ID); err != nil {
		return nil, err
	}
	old, err := s.Find(x.Actor, x.ID)
	if err != nil {
		return nil, err
	}
	mismatch := &in.Error{Reason: "STATE_CONFLICT", DetailCode: "OPERATION_MISMATCH", Field: "operationId"}
	if old != nil {
		if old.Action != x.Action || old.Input != x.Input || old.Preview != x.Preview || old.Batch != x.Batch {
			return nil, mismatch
		}
		return old, nil
	}
	r, err := s.tx.ExecContext(s.ctx, `INSERT INTO device_operations(actor_id,operation_id,action,input_digest,preview_digest,
 request_id,client_request_id,batch_id,outcome) VALUES ($1,$2,$3,$4,nullif($5,''),$6,$7,nullif($8,'')::uuid,'PROCESSING')
 ON CONFLICT DO NOTHING`, x.Actor, x.ID, x.Action, x.Input, x.Preview, x.Request, x.Client, x.Batch)
	if err != nil {
		return nil, err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return nil, err
	}
	if n != 1 {
		return nil, mismatch
	}
	return nil, nil
}
func (s Store) Finish(x Operation) error {
	return s.one(`UPDATE device_operations SET target_id=nullif($1,'')::uuid,version=nullif($2::bigint,0),outcome=$3
 WHERE actor_id=$4 AND operation_id=$5`, x.Target, x.Version, x.Outcome, x.Actor, x.ID)
}
