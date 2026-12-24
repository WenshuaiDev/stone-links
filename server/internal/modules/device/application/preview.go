package application

import (
	"context"
	"fmt"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"slices"
	"strings"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	"stone-links/server/internal/modules/device/workbook"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

const (
	ready     = "READY"
	duplicate = "DUPLICATE"
	failed    = "FAILED"
	skipped   = "SKIPPED"
	success   = "SUCCESS"
	pending   = "PENDING"
	unknown   = "UNKNOWN"
)

type batch struct {
	Total            int32
	ID, Kind, Reason string
	Group            pg.GroupLabel
	GroupVersion     int64
	Impact           string
	Reserved         map[string]bool
	Access           []string
	Items            []item
}

type item struct {
	ID                               string
	Position                         int32
	Target                           *pb.Target
	OldKey                           string
	FileRow                          *workbook.Row
	Profile                          d.Profile
	Matches                          string
	Confirmed, Difference, Duplicate bool
	Result, Reason, Field            string
}

var advice = map[string]string{
	"TYPE_UNAVAILABLE":           "请填写完整有效类型路径，或联系目录管理员",
	"MODEL_AMBIGUOUS":            "匹配到多款型号，请填写唯一型号编码",
	"MODEL_NOT_SELECTABLE":       "请核对型号编码及厂商型号，或联系管理员启用",
	"MODEL_MISMATCH":             "与目标型号资料不符，请核对该列",
	"LINK_CHANGED":               "已有关联，请单独办理更正",
	"LINK_UNCHANGED":             "已关联此型号，无须重复办理",
	"DIFFERENCE_NOT_CONFIRMED":   "未确认分类或厂商差异，已跳过",
	"CODE_TAKEN":                 "设备编码已占用，请改用其他编码",
	"FILE_CODE_DUPLICATE":        "文件内编码重复，请修正涉及的所有行",
	"DUPLICATE_CONFIRM_REQUIRED": "厂商和出厂序列号相同，疑似重复，请核对后确认",
	"INVALID_STATE":              "当前状态不允许该操作，请核对设备状态",
	"DEVICE_IN_USE":              "存在需有权人员处理的业务引用",
	"MEMBERSHIP_UNCHANGED":       "成员关系未变化，无须重复办理",
	"DUPLICATE_NOT_CONFIRMED":    "未确认疑似重复，已跳过",
	"VERSION_CONFLICT":           "资料或成员关系已更新，请重新核对版本",
	"SELF_OPERATION_FORBIDDEN":   "本人数据授权引用此组，请其他维护员办理",
	"PREVIEW_STALE":              "预览依据已变化，请重新预览",
	"INVALID_ARGUMENT":           "字段格式或内容不符合要求，请修正后重传",
	"FORBIDDEN":                  "无操作权限，请核对授权范围",
	"TARGET_NOT_FOUND":           "目标不存在或不可见",
	"OUTCOME_UNKNOWN":            "结果待核对，请按操作编号查询，勿重复提交",
	"DEPENDENCY_UNAVAILABLE":     "依赖服务不可用，请先核对办理结果",
	"TASK_EXPIRED":               "批次已过期，请先核对已完成项，再重新预览",
	"SESSION_INVALID":            "原会话已失效，未开始项请重新预览",
}

func message(code string) *string {
	if code == "" {
		return nil
	}
	if v, ok := advice[code]; ok {
		return &v
	}
	return pointer("请核对办理结果和最新资料")
}
func sum(c *pb.Counts, result string) {
	c.Total++
	switch result {
	case ready:
		c.Ready++
	case duplicate:
		c.Duplicate++
	case failed:
		c.Failed++
	case skipped:
		c.Skipped++
	case success:
		c.Success++
	case pending:
		c.Pending++
	case unknown:
		c.Unknown++
	default:
		c.Processing++
	}
}
func present(x item) *pb.ItemResult {
	r := &pb.ItemResult{ItemId: x.ID, Position: x.Position, Result: x.Result, ReasonCode: nonempty(x.Reason), Field: nonempty(x.Field), Message: message(x.Reason)}
	if x.FileRow != nil {
		r.RowNumber = &x.FileRow.Number
		r.OriginalCells = x.FileRow.Cells[:]
		r.Input = input(x.Profile)
		r.EffectiveType = effective(x.Profile)
		r.ModelSummary = summary(x.Profile)
		r.MatchedBy = nonempty(x.Profile.MatchedBy)
		r.CatalogStamp = x.Profile.Stamp
		if x.FileRow.Problem != "" && x.Reason == "INVALID_ARGUMENT" {
			r.Message = &x.FileRow.Problem
		}
	}
	return r
}
func summarize(r *pb.ItemResult, x pg.Device) {
	r.DeviceId = &x.ID
	r.CatalogStamp = x.Stamp
	r.EffectiveType = effective(x.Profile)
	r.ModelSummary = summary(x.Profile)
	r.DeviceCode = &x.Code
	r.Name = &x.Name
	r.Version = &x.Version
	r.MembershipVersion = &x.MembershipVersion
	r.Status = pointer(status(x.Status))
}
func transfer(kind string) bool { return kind == d.Join || kind == d.Leave }
func assess(p in.Plan, x pg.Device, b *batch, t *pb.Target, blocked bool) (string, string) {
	if x.ID == "" {
		return failed, "TARGET_NOT_FOUND"
	}
	if transfer(b.Kind) {
		if !scope.Transfer(p, x.ID, x.Creator, x.GroupIDs(), b.Group.ID, b.Kind == d.Join) {
			return failed, "FORBIDDEN"
		}
		if blocked {
			return failed, "SELF_OPERATION_FORBIDDEN"
		}
	} else if !allowed(p, x) {
		return failed, "FORBIDDEN"
	}
	if x.Stamp != t.CatalogStamp || x.Version != t.ExpectedVersion || ((transfer(b.Kind) || b.Kind == d.Retire || b.Kind == d.Delete) && x.MembershipVersion != t.ExpectedMembershipVersion) {
		return failed, "VERSION_CONFLICT"
	}
	if b.Kind == d.Retire && x.Wired {
		return failed, "DEVICE_IN_USE"
	}
	_, _, why := d.Transition(x.Status, b.Kind, len(x.Groups) > 0 || x.Referenced, slices.Contains(x.GroupIDs(), b.Group.ID))
	if why == "MEMBERSHIP_UNCHANGED" {
		return skipped, why
	}
	if why != "" {
		return failed, why
	}
	return ready, ""
}

func deviceMap(db pg.Store, p in.Plan, ids []string) (map[string]pg.Device, error) {
	result := map[string]pg.Device{}
	if len(ids) == 0 {
		return result, nil
	}
	q, err := queryDevices(db, plan(p, a.DeviceRead), nil, ids)
	if err != nil {
		return nil, err
	}
	rows, err := db.Devices(q, len(ids), 0)
	if err != nil {
		return nil, err
	}
	for _, x := range rows {
		result[x.ID] = x
	}
	return result, nil
}
func (s *Service) previewAction(ctx context.Context, v in.View, p in.Plan, kind string, targets []*pb.Target, group, reason string) (*pb.BatchPreview, error) {
	if len(targets) == 0 || len(targets) > 200 {
		return nil, invalid("items")
	}
	var ok bool
	reason, ok = d.Text(reason, kind == d.Retire, 256)
	if !ok {
		return nil, invalid("reason")
	}
	ids := make([]string, 0, len(targets))
	for i, t := range targets {
		if targetOK(t) != nil || slices.Contains(ids, t.GetDeviceId()) {
			return nil, invalid(fmt.Sprintf("items[%d]", i))
		}
		ids = append(ids, t.DeviceId)
	}
	db := pg.From(ctx, v)
	b := &batch{ID: uuid.NewString(), Kind: kind, Reason: reason}
	out := &pb.BatchPreview{BatchId: b.ID, Counts: &pb.Counts{}}
	var blocked bool
	var actions []string
	switch kind {
	case d.Enable:
		out.Summary = "首次启用后永久不能修改编码，重新启用保留首次启用时间"
	case d.Disable:
		out.Summary = "停用后仍保留资料、分组和授权"
	case d.Retire:
		out.Summary = "退役后不可恢复，永久占用编码，保留末次采集配置。请先停用并由有权人员解除全部接线。原因：" + reason
	case d.Delete:
		out.Summary = "档案将退出台账，释放设备编码。有关联的设备不可删除。"
	case d.Join, d.Leave:
		g, err := loadGroup(db, p, group, false)
		if err != nil {
			return nil, err
		}
		b.Group = g.GroupLabel
		b.GroupVersion = g.Version
		if p.Reference == nil {
			return nil, fail("DEPENDENCY_UNAVAILABLE")
		}
		blocked, actions, b.Impact, err = p.Reference(a.DevicesByGroup, g.ID)
		if err != nil {
			return nil, err
		}
		out.Group = groupLabel(b.Group)
		out.Joining = pointer(kind == d.Join)
		verb := "移出"
		if kind == d.Join {
			verb = "加入"
		}
		out.Summary = verb + "分组「" + g.Name + "」"
		out.Warnings = []string{"成员变化会影响按组授权，其他授权仍可能保留访问。"}
	}
	facts, err := deviceMap(db, p, ids)
	if err != nil {
		return nil, err
	}
	for i, t := range targets {
		x := facts[t.DeviceId]
		it := item{ID: uuid.NewString(), Position: int32(i + 1), Target: t}
		it.Result, it.Reason = assess(p, x, b, t, blocked)
		if kind == d.Delete && it.Result == ready {
			it.OldKey = x.DuplicateKey()
		}
		r := present(it)
		if x.ID != "" {
			summarize(r, x)
			if it.Result == ready {
				r.AffectedActions = actions
				if kind == d.Enable {
					prompt := "重新启用，保留首次启用时间"
					if x.Status == d.Pending {
						prompt = "首次启用，启用后永久不能修改编码"
					}
					r.Message = &prompt
				}
			}
		}
		sum(out.Counts, it.Result)
		out.Items = append(out.Items, r)
		b.Items = append(b.Items, it)
	}
	out.PreviewToken, out.ExpiresAt, err = s.save(ctx, p, &preview{Batch: b})
	return out, err
}
func (s *Service) PreviewEnable(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r, err := s.previewAction(ctx, v, p, d.Enable, m.(*pb.PreviewEnableRequest).Items, "", "")
	return &pb.PreviewEnableResponse{Preview: r}, err
}
func (s *Service) PreviewDisable(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.PreviewDisableRequest)
	r, err := s.previewAction(ctx, v, p, d.Disable, req.Items, "", req.GetReason())
	return &pb.PreviewDisableResponse{Preview: r}, err
}
func (s *Service) PreviewRetire(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.PreviewRetireRequest)
	if strings.TrimSpace(req.Reason) == "" {
		return nil, invalid("reason")
	}
	r, err := s.previewAction(ctx, v, p, d.Retire, req.Items, "", req.Reason)
	return &pb.PreviewRetireResponse{Preview: r}, err
}
func (s *Service) PreviewDelete(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r, err := s.previewAction(ctx, v, p, d.Delete, m.(*pb.PreviewDeleteRequest).Items, "", "")
	return &pb.PreviewDeleteResponse{Preview: r}, err
}
func (s *Service) PreviewMembership(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.PreviewMembershipRequest)
	kind := d.Leave
	if req.Joining {
		kind = d.Join
	}
	r, err := s.previewAction(ctx, v, p, kind, req.Items, req.GroupId, "")
	return &pb.PreviewMembershipResponse{Preview: r}, err
}
