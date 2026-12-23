package export

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	in "stone-links/server/internal/modules/identity/port/inbound"
	"stone-links/server/internal/modules/identity/port/inbound/delivery"
)

func (s *Service) StartExport(ctx context.Context, _ in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.StartExportRequest)
	if !valid(r.OperationId) {
		return nil, invalid("operationId")
	}
	if !valid(r.PreviewToken) {
		return nil, invalid("previewToken")
	}
	owner := p.Subject.ID
	input := digest(r)
	replay := func() (proto.Message, error) {
		_, x, err := s.lookup(ctx, p, "", r.OperationId)
		if err != nil {
			return nil, err
		}
		return &pb.StartExportResponse{Job: x}, nil
	}
	var saved string
	err := s.db.QueryRowContext(ctx, `SELECT input_digest FROM device_operations WHERE actor_id=$1 AND operation_id=$2`, owner, r.OperationId).Scan(&saved)
	if err == nil {
		if saved != input {
			return nil, conflict("OPERATION_MISMATCH")
		}
		return replay()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	x, err := s.load(ctx, p, r)
	if err != nil {
		return nil, err
	}
	err = in.RunModule(ctx, false, func(v in.View, plan in.Plan) error {
		now, _, err := selectRows(ctx, v, plan, x.Filter, x.Selection)
		if err != nil {
			return err
		}
		if digest(now) != digest(x.Rows) {
			return stale()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	id := uuid.NewString()
	expires := time.Now().UTC().Add(15 * time.Minute).Truncate(time.Microsecond)
	rowCount := len(x.Rows)
	jobCtx, stop := context.WithCancel(in.TaskContext(ctx))
	detach := context.AfterFunc(s.ctx, stop)
	j := &job{service: s, info: &pb.ExportJob{ExportId: id, OperationId: r.OperationId, Status: "QUEUED", RowCount: int32(rowCount), ExpiresAt: timestamppb.New(expires)},
		session: x.Session, owner: p.Subject, ceiling: x.Rows, stop: func() { detach(); stop() }}
	grants := map[string]bool{}
	for _, b := range j.ceiling {
		for _, id := range b.Grants {
			grants[id] = true
		}
		j.ids = append(j.ids, b.ID)
	}
	var previous string
	err = in.RunModule(ctx, true, func(v in.View, _ in.Plan) error {
		tx := v.Native().(*sql.Tx)
		var e error
		previous, e = operation(ctx, tx, owner, r.OperationId, input, digest(r.PreviewToken), id)
		if e != nil {
			return e
		}
		if previous != "" {
			in.Result(ctx).SkipAudit = true
			return nil
		}
		if !time.Now().Before(x.Expires) {
			return stale()
		}
		fillAudit(ctx, id, r.OperationId, "START", rowCount)
		_, e = tx.ExecContext(ctx, `INSERT INTO device_export_jobs(id,actor_id,operation_id,session_digest,selection_digest,sources_digest,row_count,status,expires_at) VALUES ($1,$2,$3,$4,$5,$6,$7,'QUEUED',$8)`, id, owner, r.OperationId, j.session, digest(j.ids), digest(x.Rows), rowCount, expires)
		return e
	})
	if err != nil {
		j.stop()
		return nil, err
	}
	if previous != "" {
		j.stop()
		return replay()
	}
	principal, _ := in.BrowserSession(ctx)
	j.task, err = delivery.Start(ctx, guard{j.owner, principal.AuthVersion, grants}, j.owner, principal.AuthVersion, rpc, j.selectBounded, j.expire, j.record)
	if err != nil {
		return nil, err
	}
	s.jobs.Store(id, j)
	s.workers.Add(1)
	go j.generate(jobCtx)
	return &pb.StartExportResponse{Job: j.status()}, nil
}
