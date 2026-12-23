package export

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	"stone-links/server/internal/access"
	"stone-links/server/internal/modules/device/workbook"
	in "stone-links/server/internal/modules/identity/port/inbound"
	"stone-links/server/internal/modules/identity/port/inbound/delivery"
)

type Service struct {
	db      *sql.DB
	cache   *redis.Client
	jobs    sync.Map
	ctx     context.Context
	cancel  context.CancelFunc
	workers sync.WaitGroup
}

func (s *Service) Start(ctx context.Context, db *sql.DB, cache *redis.Client) error {
	s.ctx, s.cancel = context.WithCancel(ctx)
	s.db = db
	s.cache = cache
	_, err := db.ExecContext(ctx, `UPDATE device_export_jobs SET status='EXPIRED',reason_code='TASK_EXPIRED' WHERE status IN ('GENERATING','QUEUED','READY')`)
	return err
}
func (s *Service) Close() { s.cancel(); s.workers.Wait() }

type job struct {
	mu              sync.Mutex
	info            *pb.ExportJob
	session         string
	owner           in.Subject
	ids             []string
	ceiling         []bound
	task            *delivery.Task
	downloadStarted atomic.Bool
	data            []byte
	file            string
	service         *Service
	stop            context.CancelFunc
}

func (j *job) status() *pb.ExportJob {
	j.mu.Lock()
	defer j.mu.Unlock()
	return proto.Clone(j.info).(*pb.ExportJob)
}
func (j *job) expire() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.stop()
	clear(j.data)
	j.data = nil
	x := j.info
	if x.Status != "FAILED" && x.Status != "CANCELLED" {
		x.Status = "CANCELLED"
		x.ReasonCode = proto.String("EXPORT_SCOPE_CHANGED")
		if j.service.ctx.Err() != nil || !time.Now().Before(x.ExpiresAt.AsTime()) {
			x.Status = "EXPIRED"
			x.ReasonCode = proto.String("TASK_EXPIRED")
		}
	}
	x.Parts = 0
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, _ = j.service.db.ExecContext(ctx, `UPDATE device_export_jobs SET status=$2,reason_code=$3 WHERE id=$1`, x.ExportId, x.Status, x.ReasonCode)
	j.service.jobs.Delete(x.ExportId)
}

// A job captures a capability to recheck its original browser session. It
// cannot supply a different RPC or actor, or look up an arbitrary credential.
type guard struct {
	owner   in.Subject
	version int64
	grants  map[string]bool
}

const rpc = "/device.v1.DeviceService/StartExport"

func (guard) VerifyApplication(context.Context, string, string) (in.Subject, int64, error) {
	return in.Subject{}, 0, &in.Error{Reason: "FORBIDDEN"}
}
func (g guard) Execute(ctx context.Context, user in.Subject, version int64, method string, write bool, fn func(in.View, in.Plan) error) error {
	if user != g.owner || version != g.version || method != rpc || write {
		return &in.Error{Reason: "FORBIDDEN"}
	}
	return in.RunModule(in.WithModuleResult(ctx, &in.ModuleResult{}), false, func(v in.View, p in.Plan) error {
		// delivery.Start freezes the input grant set. Restrict it to the union
		// of original matches. selectBounded also verifies each per-row source.
		p.Branches = slices.DeleteFunc(slices.Clone(p.Branches), func(b in.Branch) bool { return !g.grants[b.GrantID] })
		return fn(v, p)
	})
}

var zone = time.FixedZone("北京时间", 8*3600)
var statuses = map[pb.DeviceStatus]string{1: "待启用", 2: "已启用", 3: "已停用", 4: "已退役"}

func textRow(r *pb.DeviceDetail, groups []*pb.GroupLabel) []string {
	d := r.Device
	labels := make([]string, len(groups))
	for i, g := range groups {
		labels[i] = g.Name
	}
	slices.Sort(labels)
	format := func(t *timestamppb.Timestamp) string { return t.AsTime().In(zone).Format("2006-01-02 15:04:05.999999") }
	return []string{d.DeviceCode, d.Name, strings.Join(d.EffectiveType.PathNames, "/"), d.ModelSummary.GetCode(), d.ModelSummary.GetName(), d.Manufacturer, d.ModelSummary.GetVendorModel(), d.ModelSummary.GetHardwareVersion(), d.SerialNumber, statuses[d.Status], strings.Join(slices.Compact(labels), "、"), r.Remark, format(d.CreatedAt), format(d.UpdatedAt)}
}

type readKey struct{}
type readBlock struct {
	start, end int
	rows       [][]string
}

func (j *job) selectBounded(ctx context.Context, v in.View, p in.Plan) ([]string, error) {
	now, rows, err := selectRows(ctx, v, p, nil, j.ids)
	if err != nil {
		return nil, err
	}
	if len(now) != len(j.ceiling) {
		return nil, conflict("EXPORT_SCOPE_CHANGED")
	}
	block, _ := ctx.Value(readKey{}).(*readBlock)
	for i, b := range now {
		if !retains(j.ceiling[i], b) {
			return nil, conflict("EXPORT_SCOPE_CHANGED")
		}
		if block != nil && i >= block.start && i < block.end {
			block.rows = append(block.rows, textRow(rows[i], j.ceiling[i].Groups))
		}
	}
	return j.ids, nil
}

func fillAudit(ctx context.Context, id, operation, phase string, count int) {
	*in.Result(ctx) = in.ModuleResult{TargetType: "device.export", TargetID: id, Category: "SECURITY", OperationID: operation, Summary: phase, Count: int64(count)}
}
func (j *job) record(ctx context.Context, _ in.Subject, _, phase string) error {
	// START and explicit cancellation are already audited with the operation.
	if phase != "COMPLETE" && phase != "DOWNLOAD" && phase != "CANCEL" && phase != "DENY" {
		return nil
	}
	x := j.status()
	if phase == "CANCEL" || phase == "DENY" {
		if phase == "CANCEL" && x.Status == "CANCELLED" && x.ReasonCode == nil {
			return nil
		}
		reason := "CANCELED"
		if x.Status == "FAILED" {
			reason = "FAILED"
		} else if phase == "DENY" {
			reason = "DENIED"
		}
		in.ReportTaskFailure(ctx, in.ModuleResult{TargetType: "device.export", TargetID: x.ExportId, OperationID: x.OperationId, Summary: reason, Count: int64(x.RowCount)})
		return nil
	}
	c, cancel := context.WithTimeout(in.WithModuleResult(ctx, &in.ModuleResult{}), 2*time.Second)
	defer cancel()
	return in.RunModule(c, true, func(v in.View, _ in.Plan) error {
		fillAudit(c, x.ExportId, x.OperationId, phase, int(x.RowCount))
		return nil
	})
}
func (j *job) generate(ctx context.Context) {
	// Monitor with its own result metadata and deadline, independent of HTTP.
	defer j.service.workers.Done()
	defer j.task.Close(context.WithoutCancel(ctx))
	deadline, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	lines := [][]string{headers}
	for i := 0; i < len(j.ids); i += 2000 {
		block := &readBlock{start: i, end: min(i+2000, len(j.ids))}
		if err := j.task.Checkpoint(context.WithValue(deadline, readKey{}, block), j.owner, "READ", nil); err != nil {
			return
		}
		lines = append(lines, block.rows...)
		j.mu.Lock()
		j.info.Status = "GENERATING"
		j.info.Progress = int32(block.end * 90 / len(j.ids))
		if _, err := j.service.db.ExecContext(deadline, "UPDATE device_export_jobs SET progress=$2,status='GENERATING' WHERE id=$1 AND status IN ('QUEUED','GENERATING')", j.info.ExportId, j.info.Progress); err != nil {
			j.mu.Unlock()
			return
		}
		j.mu.Unlock()
	}
	data, err := workbook.Export(lines)
	if err != nil || len(data) > 16<<20 {
		j.mu.Lock()
		j.info.Status = "FAILED"
		j.info.ReasonCode = proto.String("FILE_TOO_LARGE")
		j.mu.Unlock()
		return
	}
	if err = j.task.Checkpoint(deadline, j.owner, "COMPLETE", nil); err != nil {
		return
	}
	expires := time.Now().UTC().Add(15 * time.Minute).Truncate(time.Microsecond)
	j.mu.Lock()
	if ctx.Err() != nil || j.info.Status != "GENERATING" {
		j.mu.Unlock()
		return
	}
	res, err := j.service.db.ExecContext(deadline, `UPDATE device_export_jobs SET status='READY',progress=100,expires_at=$2 WHERE id=$1 AND status IN ('QUEUED','GENERATING')`, j.info.ExportId, expires)
	if err != nil {
		j.mu.Unlock()
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		j.mu.Unlock()
		return
	}
	j.info.Progress = 100
	j.info.Status = "READY"
	j.info.ExpiresAt = timestamppb.New(expires)
	j.data = data
	j.info.Parts = int32((len(data) + partSize - 1) / partSize)
	j.file = fmt.Sprintf("设备台账-%s-%s.xlsx", time.Now().In(zone).Format("20060102"), j.info.ExportId[:8])
	j.mu.Unlock()
	idle, stop := context.WithDeadline(ctx, expires)
	defer stop()
	_ = j.task.Monitor(idle)
}
func (s *Service) lookup(ctx context.Context, p in.Plan, id, op string) (*job, *pb.ExportJob, error) {
	if (id == "") == (op == "") || id != "" && !valid(id) || op != "" && !valid(op) {
		return nil, nil, invalid("exportId")
	}
	x := &pb.ExportJob{}
	var expiry time.Time
	err := s.db.QueryRowContext(ctx, `SELECT id,operation_id,status,row_count,progress,expires_at,reason_code FROM device_export_jobs
 WHERE actor_id=$1 AND session_digest=$2 AND (id=nullif($3,'')::uuid OR operation_id=nullif($4,'')::uuid)`, p.Subject.ID, in.SessionKey(ctx), id, op).Scan(&x.ExportId, &x.OperationId, &x.Status, &x.RowCount, &x.Progress, &expiry, &x.ReasonCode)
	if errors.Is(err, sql.ErrNoRows) {
		in.ReportTaskFailure(ctx, in.ModuleResult{TargetType: "device.export", TargetID: id, OperationID: op, Summary: "DENIED"})
		return nil, nil, missing()
	}
	if err != nil {
		return nil, nil, err
	}
	x.ExpiresAt = timestamppb.New(expiry)
	if value, ok := s.jobs.Load(x.ExportId); ok {
		j := value.(*job)
		if j.owner != p.Subject || j.session != in.SessionKey(ctx) {
			return nil, nil, missing()
		}
		if !time.Now().Before(expiry) {
			j.mu.Lock()
			j.info.ExpiresAt = x.ExpiresAt
			j.mu.Unlock()
			j.task.Close(ctx)
		}
		return j, j.status(), nil
	}
	if x.Status == "READY" {
		// No in-memory bytes remain, including when persisting the terminal
		// state failed during a temporary storage outage.
		x.Status = "EXPIRED"
	}
	if x.Status == "EXPIRED" {
		x.ReasonCode = proto.String("TASK_EXPIRED")
	}
	return nil, x, nil
}
func (s *Service) GetExportStatus(ctx context.Context, _ in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.GetExportStatusRequest)
	if (r.OperationId == nil) == (r.ExportId == nil) {
		return nil, invalid("exportId")
	}
	j, job, err := s.lookup(ctx, p, r.GetExportId(), r.GetOperationId())
	if err != nil {
		return nil, err
	}
	if j != nil && job.Status == "READY" {
		// Recheck a finished result when the owner returns between monitor ticks.
		// A cancelled response must not advertise any downloadable parts.
		_ = j.task.Checkpoint(ctx, p.Subject, "IDLE", nil)
		job = j.status()
	}
	return &pb.GetExportStatusResponse{Job: job}, nil
}

func (s *Service) DownloadExportPart(ctx context.Context, _ in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.DownloadExportPartRequest)
	j, x, err := s.lookup(ctx, p, r.ExportId, "")
	if err != nil {
		return nil, err
	}
	deny := func() {
		in.ReportTaskFailure(ctx, in.ModuleResult{TargetType: "device.export", TargetID: x.ExportId, OperationID: x.OperationId, Summary: "DENIED"})
	}
	if j == nil || x.Status != "READY" {
		deny()
		return nil, conflict("TASK_EXPIRED")
	}
	if r.Part < 1 || r.Part > x.Parts {
		deny()
		return nil, invalid("part")
	}
	// A client can request a non-first part directly. Record the beginning
	// of delivery even when the first requested range starts in the middle.
	if r.Part == 1 || !j.downloadStarted.Load() {
		if err = j.task.Checkpoint(ctx, p.Subject, "DOWNLOAD", nil); err != nil {
			return nil, conflict("EXPORT_SCOPE_CHANGED")
		}
		j.downloadStarted.Store(true)
	}
	out := &pb.DownloadExportPartResponse{ExportId: r.ExportId, Part: r.Part, Parts: x.Parts}
	err = j.task.Checkpoint(ctx, p.Subject, "SEND", func(_ in.View, _ []string) error {
		j.mu.Lock()
		defer j.mu.Unlock()
		if !time.Now().Before(j.info.ExpiresAt.AsTime()) || j.info.Status != "READY" {
			return conflict("TASK_EXPIRED")
		}
		offset := int(r.Part-1) * partSize
		out.TotalBytes = int64(len(j.data))
		out.Workbook = &pb.Workbook{FileName: j.file, MediaType: workbook.MediaType, ContentBase64: base64.StdEncoding.EncodeToString(j.data[offset:min(offset+partSize, len(j.data))])}
		return nil
	})
	if err != nil {
		return nil, conflict("EXPORT_SCOPE_CHANGED")
	}
	return out, nil
}
func (s *Service) CancelExport(ctx context.Context, _ in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	r := msg.(*pb.CancelExportRequest)
	if !valid(r.OperationId) {
		return nil, invalid("operationId")
	}
	j, x, err := s.lookup(ctx, p, r.ExportId, "")
	if err != nil {
		return nil, err
	}
	id := in.AuditFrom(ctx).RequestID
	err = in.RunModule(ctx, true, func(v in.View, _ in.Plan) error {
		tx := v.Native().(*sql.Tx)
		existing, e := operation(ctx, tx, p.Subject.ID, r.OperationId, digest(r), "", r.ExportId)
		if e != nil {
			return e
		}
		if existing != "" {
			if existing != x.ExportId {
				return conflict("OPERATION_MISMATCH")
			}
			in.Result(ctx).SkipAudit = true
			return tx.QueryRowContext(ctx, "SELECT request_id FROM device_operations WHERE actor_id=$1 AND operation_id=$2", p.Subject.ID, r.OperationId).Scan(&id)
		}
		if j == nil {
			return conflict("TASK_EXPIRED")
		}
		fillAudit(ctx, x.ExportId, r.OperationId, "CANCEL", int(x.RowCount))
		_, e = tx.ExecContext(ctx, "UPDATE device_export_jobs SET status='CANCELLED',reason_code=NULL WHERE id=$1", x.ExportId)
		return e
	})
	if err != nil {
		return nil, err
	}
	if j != nil {
		j.mu.Lock()
		j.info.Status = "CANCELLED"
		j.info.ReasonCode = nil
		j.mu.Unlock()
		j.task.Close(ctx)
	}
	return &pb.CancelExportResponse{Receipt: &pb.Receipt{OperationId: r.OperationId, RequestId: id, Outcome: "SUCCESS", TargetId: &r.ExportId}}, nil
}

// The unique actor/operation and preview constraints arbitrate concurrent
// confirmations. Only the transaction that inserted the receipt starts work.
func operation(ctx context.Context, tx *sql.Tx, owner, op, input, token, id string) (string, error) {
	audit := in.AuditFrom(ctx)
	res, err := tx.ExecContext(ctx, `INSERT INTO device_operations(actor_id,operation_id,action,input_digest,preview_digest,request_id,client_request_id,target_id,outcome)
 VALUES($1,$2,$3,$4,nullif($5,''),$6,$7,$8,'SUCCESS') ON CONFLICT DO NOTHING`, owner, op, access.DeviceExport, input, token, audit.RequestID, audit.ClientRequestID, id)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return "", nil
	}
	var previous string
	err = tx.QueryRowContext(ctx, `SELECT target_id FROM device_operations WHERE actor_id=$1 AND operation_id=$2 AND action=$3 AND input_digest=$4`, owner, op, access.DeviceExport, input).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return "", conflict("OPERATION_MISMATCH")
	}
	return previous, err
}
