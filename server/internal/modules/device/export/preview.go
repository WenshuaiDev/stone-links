// Package export keeps files in the originating process. PostgreSQL stores
// receipts and hashes for reconciliation, never a reusable access decision.
package export

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	"stone-links/server/internal/modules/device/application"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

var headers = []string{"设备编码", "名称", "类型路径", "型号编码", "型号名称", "厂商", "厂商型号", "硬件版本", "出厂序列号", "管理状态", "本人可见分组", "备注", "创建时间（北京时间）", "实物最后修改时间（北京时间）"}

const maxRows = 10000
const partSize = 256 << 10

type preview struct {
	Owner, Session string
	Selection      []string
	Filter         *pb.DeviceFilter
	Rows           []bound
	Expires        time.Time
}
type bound struct {
	ID                         string
	Version, MembershipVersion int64
	CatalogStamp               string
	Groups                     []*pb.GroupLabel
	Sources                    []string
	Grants                     []string
}

func digest(x any) string {
	b, _ := json.Marshal(x)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func valid(id string) bool {
	v, e := uuid.Parse(id)
	return e == nil && v != uuid.Nil && id == v.String()
}
func invalid(f string) error  { return &in.Error{Reason: "INVALID_ARGUMENT", Field: f} }
func conflict(s string) error { return &in.Error{Reason: "STATE_CONFLICT", DetailCode: s} }
func missing() error          { return &in.Error{Reason: "TARGET_NOT_FOUND"} }
func stale() error            { return &in.Error{Reason: "PREVIEW_STALE"} }
func checkIDs(ids []string) error {
	if len(ids) < 1 || len(ids) > 200 {
		return invalid("selection.deviceIds")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !valid(id) || seen[id] {
			return invalid("selection.deviceIds")
		}
		seen[id] = true
	}
	return nil
}

// Recreate the projection from the authenticated snapshot. Two grants
// exchanging targets is a change even if the two unions are identical.
func selectRows(ctx context.Context, v in.View, p in.Plan, filter *pb.DeviceFilter, ids []string) ([]bound, []*pb.DeviceDetail, error) {
	rows, groups, err := application.ExportRows(ctx, v, p, filter, ids)
	if err != nil {
		return nil, nil, err
	}
	if len(rows) > maxRows {
		return nil, nil, invalid("filter.rowLimit")
	}
	bounds := make([]bound, len(rows))
	for i, r := range rows {
		d := r.Device
		// Only a grant satisfying this row and its complete read dependency
		// is an original delivery source. Other grants may be revoked safely.
		b := bound{ID: d.DeviceId, Version: d.Version, MembershipVersion: d.MembershipVersion, CatalogStamp: d.CatalogStamp, Groups: d.Groups}
		for index := range p.Branches {
			single := p
			single.Branches = p.Branches[index : index+1]
			hits := scope.Sources(single, d.DeviceId, r.CreatedBy.Id, groups[d.DeviceId])
			if len(hits) > 0 {
				b.Grants = append(b.Grants, p.Branches[index].GrantID)
				b.Sources = append(b.Sources, hits...)
			}
		}
		if len(b.Sources) == 0 {
			return nil, nil, conflict("EXPORT_SCOPE_CHANGED")
		}
		slices.Sort(b.Sources)
		slices.Sort(b.Grants)
		bounds[i] = b
	}
	return bounds, rows, nil
}
func retains(a, b bound) bool {
	if a.ID != b.ID || a.Version != b.Version || a.MembershipVersion != b.MembershipVersion || a.CatalogStamp != b.CatalogStamp {
		return false
	}
	for _, k := range a.Sources {
		if !slices.Contains(b.Sources, k) {
			return false
		}
	}
	for _, g := range a.Groups {
		if !slices.ContainsFunc(b.Groups, func(h *pb.GroupLabel) bool { return h.GroupId == g.GroupId && h.Name == g.Name }) {
			return false
		}
	}
	return true
}
func (s *Service) PreviewExport(ctx context.Context, v in.View, p in.Plan, msg proto.Message) (proto.Message, error) {
	req := msg.(*pb.PreviewExportRequest)
	x := preview{Owner: p.Subject.ID, Session: in.SessionKey(ctx), Filter: req.GetFilter(), Expires: time.Now().UTC().Add(5 * time.Minute).Truncate(time.Microsecond)}
	if p.NextChangeAt != nil && p.NextChangeAt.Before(x.Expires) {
		x.Expires = *p.NextChangeAt
	}
	principal, _ := in.BrowserSession(ctx)
	if principal.AbsoluteExpiresAt.Before(x.Expires) {
		x.Expires = principal.AbsoluteExpiresAt
	}
	if sel := req.GetSelection(); sel != nil {
		if err := checkIDs(sel.DeviceIds); err != nil {
			return nil, err
		}
		x.Selection = sel.DeviceIds
	} else if x.Filter == nil {
		return nil, invalid("filter")
	}
	rows, _, err := selectRows(ctx, v, p, x.Filter, x.Selection)
	if err != nil {
		return nil, err
	}
	x.Rows = rows
	out := &pb.Preview{PreviewToken: uuid.NewString(), Summary: fmt.Sprintf("可导出 %d 台，下载前将重新核对权限", len(rows)), ExpiresAt: timestamppb.New(x.Expires)}
	eligible := map[string]bool{}
	for _, r := range rows {
		eligible[r.ID] = true
	}
	for i, id := range x.Selection {
		item := &pb.ItemResult{ItemId: uuid.NewString(), Position: int32(i + 1), Result: "READY", DeviceId: proto.String(id)}
		if !eligible[id] {
			item.Result = "FAILED"
			item.DeviceId = nil
			item.ReasonCode = proto.String("FORBIDDEN")
			item.Message = proto.String("目标不可见或无导出权限")
		}
		out.Items = append(out.Items, item)
	}
	if len(rows) > 0 {
		raw, err := json.Marshal(x)
		if err != nil {
			return nil, err
		}
		if !time.Now().Before(x.Expires) {
			return nil, stale()
		}
		deadline := x.Expires.Add(time.Millisecond - time.Nanosecond).UnixMilli()
		if err = s.cache.Do(ctx, "SET", "device:export:"+digest(out.PreviewToken), raw, "PXAT", deadline, "NX").Err(); err != nil {
			return nil, &in.Error{Reason: "DEPENDENCY_UNAVAILABLE"}
		}
	} else {
		out.Warnings = []string{"没有可导出的设备，请调整选择或筛选条件"}
	}
	return &pb.PreviewExportResponse{Preview: out, EligibleCount: int32(len(rows)), Fields: headers}, nil
}

func (s *Service) load(ctx context.Context, p in.Plan, r *pb.StartExportRequest) (*preview, error) {
	raw, err := s.cache.Get(ctx, "device:export:"+digest(r.PreviewToken)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, stale()
	}
	if err != nil {
		return nil, &in.Error{Reason: "DEPENDENCY_UNAVAILABLE"}
	}
	var x preview
	if json.Unmarshal(raw, &x) != nil || x.Owner != p.Subject.ID || x.Session != in.SessionKey(ctx) || !time.Now().Before(x.Expires) || len(x.Rows) == 0 {
		return nil, stale()
	}
	if x.Filter != nil {
		if len(r.ConfirmedDeviceIds) > 0 {
			return nil, invalid("confirmedDeviceIds")
		}
	} else {
		ids := make([]string, len(x.Rows))
		for i, b := range x.Rows {
			ids[i] = b.ID
		}
		if !slices.Equal(ids, r.ConfirmedDeviceIds) {
			return nil, conflict("EXPORT_SCOPE_CHANGED")
		}
	}
	return &x, nil
}
