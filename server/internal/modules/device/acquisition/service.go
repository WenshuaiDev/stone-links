// Package acquisition maintains field configuration and wiring facts inside
// the authenticated device transaction. No management operation reads samples.
package acquisition

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type Service struct {
	cache    *redis.Client
	instance string
}

func New(cache *redis.Client) *Service { return &Service{cache: cache, instance: uuid.NewString()} }

type instant = timestamppb.Timestamp

func stamp(t time.Time) *instant { return timestamppb.New(t.UTC().Truncate(time.Microsecond)) }
func ptr[T any](v T) *T          { return &v }
func nonempty[T comparable](v T) *T {
	var z T
	if v == z {
		return nil
	}
	return &v
}
func fail(reason string) error   { return &in.Error{Reason: reason} }
func invalid(field string) error { return &in.Error{Reason: "INVALID_ARGUMENT", Field: field} }
func conflict(code, field string) error {
	return &in.Error{Reason: "STATE_CONFLICT", DetailCode: code, Field: field}
}
func stale() error                               { return fail("PREVIEW_STALE") }
func missing() error                             { return fail("TARGET_NOT_FOUND") }
func denied() error                              { return fail("FORBIDDEN") }
func changed() error                             { return fail("VERSION_CONFLICT") }
func state() error                               { return conflict("INVALID_STATE", "action") }
func single(s string, n int, required bool) bool { _, ok := d.Text(s, required, n); return ok }
func has[T comparable](v T, values ...T) bool    { return slices.Contains(values, v) }
func includes(s, k string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(strings.TrimSpace(k)))
}
func wire(m proto.Message) string {
	return (protojson.MarshalOptions{EmitDefaultValues: true}).Format(m)
}
func status(v string) pb.DeviceStatus {
	return pb.DeviceStatus(pb.DeviceStatus_value["DEVICE_STATUS_"+v])
}
func label(x pg.Device) *pb.DeviceLabel {
	return &pb.DeviceLabel{DeviceId: x.ID, DeviceCode: x.Code, Name: x.Name, Version: x.Version, MembershipVersion: x.MembershipVersion, CatalogStamp: x.Stamp}
}
func target(x pg.Device) *pb.Target {
	return &pb.Target{DeviceId: x.ID, ExpectedVersion: x.Version, ExpectedMembershipVersion: x.MembershipVersion, CatalogStamp: x.Stamp}
}

type pager interface {
	GetPage() int32
	GetPageSize() int32
}

func page[T any](items []T, p pager) []T {
	n, size := 1, 20
	if p != nil {
		n = max(n, int(p.GetPage()))
		if p.GetPageSize() > 0 {
			size = int(p.GetPageSize())
		}
	}
	return items[min((n-1)*size, len(items)):min(n*size, len(items))]
}
func inRange(t time.Time, start, end *instant) bool {
	return (start == nil || !t.Before(start.AsTime())) && (end == nil || t.Before(end.AsTime()))
}
func badRange(from, to *instant) bool {
	return from != nil && to != nil && !from.AsTime().Before(to.AsTime())
}
func between(start, end, from, to *instant) bool {
	return (to == nil || start.AsTime().Before(to.AsTime())) && (from == nil || end == nil || end.AsTime().After(from.AsTime()))
}

type request struct {
	*Service
	ctx          context.Context
	tx           *sql.Tx
	db           pg.Store
	plan         in.Plan
	now          time.Time
	devices      map[string]pg.Device
	standards    map[string]*pb.MetricStandard
	capabilities map[string]*pb.ModelCapability
}

func (r *request) action(code string) in.Plan {
	if r.plan.PermissionCode == code {
		return r.plan
	}
	return r.plan.Related[code]
}
func (r *request) allows(code string, x pg.Device) bool {
	p := r.action(code)
	return x.ID != "" && len(p.Branches) > 0 && scope.Matches(p, x.ID, x.Creator, x.GroupIDs())
}
func (r *request) fetch(q pg.Query) error {
	items, e := r.db.Devices(q, 2147483647, 0)
	if e != nil {
		return e
	}
	for _, item := range items {
		r.devices[item.ID] = item
	}
	return nil
}
func (r *request) load(ids ...string) error {
	var pending []string
	for _, id := range ids {
		if id != "" && r.devices[id].ID == "" {
			pending = append(pending, id)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	var q pg.Query
	q.And("d.id=ANY(" + q.Arg(pending) + "::uuid[])")
	return r.fetch(q)
}
func (r *request) device(id string) (pg.Device, error) {
	if e := r.load(id); e != nil {
		return pg.Device{}, e
	}
	x := r.devices[id]
	if !r.allows(a.DeviceRead, x) {
		return x, missing()
	}
	if !r.allows(r.plan.PermissionCode, x) {
		return x, denied()
	}
	return x, nil
}
func (r *request) exec(s string, args ...any) error {
	_, e := r.tx.ExecContext(r.ctx, s, args...)
	return e
}
func (r *request) row(s string, args ...any) *sql.Row { return r.tx.QueryRowContext(r.ctx, s, args...) }
func (r *request) each(query string, scan func(*sql.Rows) error, args ...any) error {
	rows, e := r.tx.QueryContext(r.ctx, query, args...)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		if e := scan(rows); e != nil {
			return e
		}
	}
	return rows.Err()
}
func (r *request) clock() error { return r.row("SELECT clock_timestamp()").Scan(&r.now) }
func (s *Service) Handle(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	tx, ok := v.Native().(*sql.Tx)
	if !ok {
		return nil, errors.New("missing device transaction")
	}
	r := request{Service: s, ctx: ctx, tx: tx, db: pg.From(ctx, v), plan: p, devices: map[string]pg.Device{}}
	if q, ok := msg.(pager); ok && (q.GetPage() < 0 || q.GetPage() > 1000000 || !has(q.GetPageSize(), 0, 20, 50, 100)) {
		return nil, invalid("pageSize")
	}
	if e := r.clock(); e != nil {
		return nil, e
	}
	switch q := msg.(type) {
	case *pb.ListMetricStandardsRequest:
		return r.listMetricStandards(q)
	case *pb.GetMetricStandardRequest:
		return r.getMetricStandard(q)
	case *pb.ListStandardEventsRequest:
		return r.listStandardEvents(q)
	case *pb.ListStandardReferencesRequest:
		return r.listStandardReferences(q)
	case *pb.PreviewStandardChangeRequest:
		x, e := r.preview(q)
		if e != nil {
			return nil, e
		}
		return &pb.PreviewStandardChangeResponse{Preview: x}, nil
	case *pb.SaveMetricStandardRequest:
		o, e := r.commit(q, &pb.PreviewStandardChangeRequest{})
		if e != nil {
			return nil, e
		}
		return &pb.SaveMetricStandardResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.PreviewStandardDeletionRequest:
		x, e := r.preview(q)
		if e != nil {
			return nil, e
		}
		return &pb.PreviewStandardDeletionResponse{Preview: x}, nil
	case *pb.DeleteMetricStandardRequest:
		o, e := r.commit(q, &pb.PreviewStandardDeletionRequest{})
		if e != nil {
			return nil, e
		}
		return &pb.DeleteMetricStandardResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.GetStandardOperationRequest:
		o, e := r.lookup(q.OperationId, nil)
		if e != nil {
			return nil, e
		}
		return &pb.GetStandardOperationResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.GetModelCapabilityRequest:
		return r.getModelCapability(q)
	case *pb.ListCapabilityStandardsRequest:
		return r.listCapabilityStandards(q)
	case *pb.PreviewCapabilityChangeRequest:
		x, e := r.preview(q)
		if e != nil {
			return nil, e
		}
		return &pb.PreviewCapabilityChangeResponse{Preview: x}, nil
	case *pb.SaveModelCapabilityRequest:
		o, e := r.commit(q, &pb.PreviewCapabilityChangeRequest{})
		if e != nil {
			return nil, e
		}
		return &pb.SaveModelCapabilityResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.GetCapabilityOperationRequest:
		o, e := r.lookup(q.OperationId, nil)
		if e != nil {
			return nil, e
		}
		return &pb.GetCapabilityOperationResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.GetAcquisitionSummaryRequest:
		return r.getAcquisitionSummary(q)
	case *pb.ListAcquisitionChannelsRequest:
		return r.listAcquisitionChannels(q)
	case *pb.ListDeviceMetricsRequest:
		return r.listDeviceMetrics(q)
	case *pb.GetAcquisitionCapabilityRequest:
		return r.getAcquisitionCapability(q)
	case *pb.ListMetricChoicesRequest:
		return r.listMetricChoices(q)
	case *pb.PreviewChannelChangeRequest:
		x, e := r.preview(q)
		if e != nil {
			return nil, e
		}
		return &pb.PreviewChannelChangeResponse{Preview: x}, nil
	case *pb.SaveChannelChangeRequest:
		o, e := r.commit(q, &pb.PreviewChannelChangeRequest{})
		if e != nil {
			return nil, e
		}
		return &pb.SaveChannelChangeResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.PreviewMetricChangeRequest:
		x, e := r.preview(q)
		if e != nil {
			return nil, e
		}
		return &pb.PreviewMetricChangeResponse{Preview: x}, nil
	case *pb.SaveMetricChangeRequest:
		o, e := r.commit(q, &pb.PreviewMetricChangeRequest{})
		if e != nil {
			return nil, e
		}
		return &pb.SaveMetricChangeResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.PreviewChannelGenerationRequest:
		x, e := r.preview(q)
		if e != nil {
			return nil, e
		}
		return &pb.PreviewChannelGenerationResponse{Preview: x}, nil
	case *pb.GenerateChannelsRequest:
		o, e := r.commit(q, &pb.PreviewChannelGenerationRequest{})
		if e != nil {
			return nil, e
		}
		return &pb.GenerateChannelsResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.ListDeviceConnectionsRequest:
		return r.listDeviceConnections(q)
	case *pb.ListConnectionChoicesRequest:
		return r.listConnectionChoices(q)
	case *pb.PreviewConnectionChangeRequest:
		x, e := r.preview(q)
		if e != nil {
			return nil, e
		}
		return &pb.PreviewConnectionChangeResponse{Preview: x}, nil
	case *pb.SaveConnectionChangeRequest:
		o, e := r.commit(q, &pb.PreviewConnectionChangeRequest{})
		if e != nil {
			return nil, e
		}
		return &pb.SaveConnectionChangeResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	case *pb.ListAcquisitionHistoryRequest:
		return r.listAcquisitionHistory(q)
	case *pb.CheckAcquisitionRequest:
		return r.checkAcquisition(q)
	case *pb.ResolveCurrentMetricRequest:
		return r.resolveCurrentMetric(q)
	case *pb.ResolveHistoricalMetricRequest:
		return r.resolveHistoricalMetric(q)
	case *pb.GetAcquisitionOperationRequest:
		o, e := r.lookup(q.OperationId, q)
		if e != nil {
			return nil, e
		}
		return &pb.GetAcquisitionOperationResponse{Receipt: o.receipt, Rows: o.rows, Total: o.total}, nil
	}
	return nil, invalid("method")
}
