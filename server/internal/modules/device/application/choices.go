package application

import (
	"context"
	"google.golang.org/protobuf/proto"
	"slices"
	"strings"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func effective(x d.Profile) *pb.EffectiveType {
	if len(x.PathNames) == 0 {
		return nil
	}
	return &pb.EffectiveType{TypeId: x.TypeID, Name: x.PathNames[len(x.PathNames)-1], PathIds: x.PathIDs, PathNames: x.PathNames}
}
func summary(x d.Profile) *pb.ModelSummary {
	if x.ModelID == "" {
		return nil
	}
	return &pb.ModelSummary{ModelId: x.ModelID, Code: x.ModelCode, Name: x.ModelName, Manufacturer: x.Manufacturer, VendorModel: x.VendorModel, HardwareVersion: x.HardwareVersion}
}
func pathQuery(input string) (string, error) {
	if input == "" {
		return "", nil
	}
	parts := strings.Split(input, "/")
	if len(parts) > 12 {
		return "", invalid("pathQuery")
	}
	for i, x := range parts {
		v, ok := d.Text(x, true, 64)
		if !ok {
			return "", invalid("pathQuery")
		}
		parts[i] = v
	}
	return strings.Join(parts, "/"), nil
}

type choices interface {
	pager
	GetKeyword() string
	GetPathQuery() string
	GetParentId() string
	GetBrowseChildren() bool
}

func candidates(ctx context.Context, v in.View, p in.Plan, r choices, kind pb.ChoiceKind, targets []*pb.Target) ([]*pb.CatalogOption, int64, page, error) {
	pgno, err := pagination(r)
	if err != nil {
		return nil, 0, pgno, err
	}
	keyword, ok := d.Text(r.GetKeyword(), false, 64)
	if !ok {
		return nil, 0, pgno, invalid("keyword")
	}
	path, err := pathQuery(r.GetPathQuery())
	if err != nil {
		return nil, 0, pgno, err
	}
	if kind != pb.ChoiceKind_CHOICE_KIND_TYPE && kind != pb.ChoiceKind_CHOICE_KIND_MODEL {
		return nil, 0, pgno, invalid("kind")
	}
	if parent := r.GetParentId(); parent != "" && !valid(parent) {
		return nil, 0, pgno, invalid("parentId")
	}
	db := pg.From(ctx, v)
	if targets != nil {
		if len(targets) == 0 || len(targets) > 200 {
			return nil, 0, pgno, invalid("items")
		}
		ids := make([]string, 0, len(targets))
		for _, t := range targets {
			if targetOK(t) != nil || slices.Contains(ids, t.DeviceId) {
				return nil, 0, pgno, invalid("items")
			}
			ids = append(ids, t.DeviceId)
		}
		rows, err := deviceMap(db, p, ids)
		if err != nil {
			return nil, 0, pgno, err
		}
		eligible := false
		for _, t := range targets {
			x := rows[t.DeviceId]
			if x.ID == "" || !allowed(p, x) {
				continue
			}
			if !matchesTarget(x, t) {
				if len(targets) == 1 {
					return nil, 0, pgno, fail("VERSION_CONFLICT")
				}
				continue
			}
			if x.Status != d.Retired && (p.PermissionCode == a.ReplaceModel) == (x.ModelID != "") {
				eligible = true
			}
		}
		if !eligible {
			return nil, 0, pgno, missing()
		}
	}
	visible := p.PermissionCode == a.DeviceRead
	rows, total, err := db.Options(p, visible, kind == pb.ChoiceKind_CHOICE_KIND_MODEL, r.GetBrowseChildren(), keyword, path, r.GetParentId(), int(pgno.size), pgno.offset())
	if err != nil {
		return nil, 0, pgno, err
	}
	var out []*pb.CatalogOption
	for _, o := range rows {
		entry := &pb.CatalogOption{EffectiveType: effective(o.Profile), ModelSummary: summary(o.Profile)}
		if !visible && !r.GetBrowseChildren() {
			if o.ModelID != "" {
				entry.ModelTarget = &pb.ModelTarget{ModelId: o.ModelID, ExpectedVersion: o.Version, CatalogStamp: o.Stamp}
			} else {
				entry.TypeTarget = &pb.TypeTarget{TypeId: o.TypeID, ExpectedVersion: o.Version, TreeStamp: o.Stamp}
			}
		}
		out = append(out, entry)
	}
	return out, total, pgno, nil
}

func (s *Service) GetLinkedModel(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	db := pg.From(ctx, v)
	x, err := readOne(db, p, m.(*pb.GetLinkedModelRequest).DeviceId, false)
	if err != nil {
		return nil, err
	}
	if x.ModelID == "" {
		return nil, missing()
	}
	o, err := db.CurrentModel(x.ModelID)
	if err != nil {
		return nil, err
	}
	out := &pb.GetLinkedModelResponse{DeviceId: x.ID, ModelSummary: summary(o.Profile), EffectiveType: effective(o.Profile)}
	for _, code := range []string{a.MaterialPreview, a.MaterialDownload, a.MaterialHistory} {
		q := plan(p, code)
		if len(q.Branches) == 0 {
			continue
		}
		candidate, err := scope.MaterialAccess(ctx, v, q, "L2", x.ID, x.ModelID, false)
		if err != nil {
			return nil, err
		}
		if len(candidate.Branches) > 0 {
			out.AllowedActions = append(out.AllowedActions, code)
		}
	}
	return out, nil
}

func (s *Service) ListVisibleCatalogFilters(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListVisibleCatalogFiltersRequest)
	items, total, pgno, err := candidates(ctx, v, p, r, r.Kind, nil)
	return &pb.ListVisibleCatalogFiltersResponse{Items: items, Total: total, Page: pgno.number, PageSize: pgno.size}, err
}

func (s *Service) ListRegistrationOptions(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListRegistrationOptionsRequest)
	items, total, pgno, err := candidates(ctx, v, p, r, r.Kind, nil)
	return &pb.ListRegistrationOptionsResponse{Items: items, Total: total, Page: pgno.number, PageSize: pgno.size}, err
}

func (s *Service) ListDirectTypeOptions(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListDirectTypeOptionsRequest)
	items, total, pgno, err := candidates(ctx, v, p, r, pb.ChoiceKind_CHOICE_KIND_TYPE, []*pb.Target{r.Target})
	return &pb.ListDirectTypeOptionsResponse{Items: items, Total: total, Page: pgno.number, PageSize: pgno.size}, err
}

func (s *Service) ListModelBindingOptions(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListModelBindingOptionsRequest)
	items, total, pgno, err := candidates(ctx, v, p, r, pb.ChoiceKind_CHOICE_KIND_MODEL, []*pb.Target{r.Target})
	return &pb.ListModelBindingOptionsResponse{Items: items, Total: total, Page: pgno.number, PageSize: pgno.size}, err
}

func (s *Service) ListModelReplacementOptions(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListModelReplacementOptionsRequest)
	items, total, pgno, err := candidates(ctx, v, p, r, pb.ChoiceKind_CHOICE_KIND_MODEL, []*pb.Target{r.Target})
	return &pb.ListModelReplacementOptionsResponse{Items: items, Total: total, Page: pgno.number, PageSize: pgno.size}, err
}

func (s *Service) ListBatchBindingOptions(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListBatchBindingOptionsRequest)
	items, total, pgno, err := candidates(ctx, v, p, r, pb.ChoiceKind_CHOICE_KIND_MODEL, append([]*pb.Target{}, r.Items...))
	return &pb.ListBatchBindingOptionsResponse{Items: items, Total: total, Page: pgno.number, PageSize: pgno.size}, err
}
