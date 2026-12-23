package material

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/scope"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func (c call) access(source *pb.MaterialSource, code string, history bool) (in.Plan, error) {
	if source == nil {
		return in.Plan{}, invalid("source")
	}
	p := c.p
	if p.PermissionCode != code {
		p = p.Related[code]
	}
	if len(p.Branches) == 0 {
		return in.Plan{}, nil
	}
	return scope.MaterialAccess(c.ctx, c.view, p, source.Source, source.GetSourceDeviceId(), source.ModelId, history)
}

func (c call) actions(source *pb.MaterialSource, history bool) ([]string, error) {
	var actions []string
	for _, code := range []string{a.MaterialPreview, a.MaterialDownload, a.MaterialHistory} {
		plan, err := c.access(source, code, history)
		if err != nil {
			return nil, err
		}
		if len(plan.Branches) > 0 {
			actions = append(actions, code)
		}
	}
	if !history && source.GetSource() == "L1" {
		for _, code := range []string{a.MaterialManage, a.MaterialDelete} {
			if code == c.p.PermissionCode || slices.Contains(c.p.AllowedActions, code) {
				actions = append(actions, code)
			}
		}
	}
	return actions, nil
}
func (c call) collection(model string) (*pb.MaterialList, error) {
	var result pb.MaterialList
	err := c.row(`SELECT version,cover_asset_id FROM device_material_summary WHERE model_id=$1`, model).Scan(&result.CollectionVersion, &result.CoverAssetId)
	return &result, inaccessible(err)
}

type version struct {
	*pb.MaterialRow
	object, link string
}
type scanner interface{ Scan(...any) error }

func readVersion(row scanner) (version, error) {
	var x pb.MaterialRow
	var actor pb.Actor
	var metadata pb.MaterialMetadata
	var at time.Time
	var kind, object, link string
	var fields []byte
	err := row.Scan(&x.AssetId, &x.ModelId, &x.Version, &x.RevisionId, &x.RevisionNo, &x.Current, &metadata.Title, &kind, &metadata.VersionLabel, &metadata.Note, &at,
		&actor.Id, &actor.DisplayName, &fields, &x.ChangeNote, &object, &link, &x.MediaType, &x.Size, &x.Previewable)
	if err != nil {
		return version{}, inaccessible(err)
	}
	if err = json.Unmarshal(fields, &x.ChangedFields); err != nil {
		return version{}, err
	}
	metadata.Category = pb.MaterialCategory(pb.MaterialCategory_value["MATERIAL_CATEGORY_"+kind])
	x.Metadata = &metadata
	x.Actor = &actor
	x.UpdatedAt = timestamppb.New(at)
	x.External = link != ""
	return version{&x, object, link}, nil
}

const versionColumns = `SELECT m.id,m.model_id,m.version,v.id,v.revision_no,m.current_revision_id=v.id,
    v.title,v.category,v.version_label,v.note,v.created_at,v.actor_id,v.actor_name,array_to_json(v.changed_fields),v.change_note,
    coalesce(v.object_id::text,''),coalesce(v.external_url,''),coalesce(u.media_type,''),coalesce(u.size_bytes,0),
    EXISTS(SELECT FROM device_material_objects o WHERE o.upload_id=u.id AND o.kind='PREVIEW')`
const versionFrom = ` FROM device_materials m JOIN device_material_versions v ON v.asset_id=m.id
    LEFT JOIN device_material_uploads u ON u.id=v.object_id
    WHERE m.model_id=$1 AND m.deleted_at IS NULL AND (v.external_url IS NOT NULL OR u.state='PUBLISHED')`

func (c call) revision(model string, target *pb.MaterialTarget, historical, lock bool) (version, error) {
	if !valid(target.GetAssetId()) || target.GetExpectedVersion() <= 0 || !valid(target.GetRevisionId()) {
		return version{}, invalid("target")
	}
	q := versionColumns + versionFrom + " AND m.id=$2 AND v.id=$3"
	if lock {
		q += " FOR SHARE OF m"
	}
	row, err := readVersion(c.row(q, model, target.AssetId, target.RevisionId))
	if err != nil {
		return version{}, err
	}
	if row.Version != target.ExpectedVersion || historical == row.Current {
		return version{}, conflict("ASSET_VERSION_CHANGED")
	}
	return row, nil
}
func (c call) current(model string, target *pb.MaterialTarget, lock bool) (version, error) {
	return c.revision(model, target, false, lock)
}
func (c call) list(source *pb.MaterialSource, f *pb.MaterialFilter, historyID string) (*pb.MaterialList, error) {
	management := c.p.PermissionCode == a.MaterialManage || c.p.PermissionCode == a.MaterialDelete
	if source == nil || !valid(source.ModelId) {
		return nil, invalid("source")
	}
	if !management {
		plan, err := c.access(source, c.p.PermissionCode, false)
		if err != nil {
			return nil, err
		}
		if len(plan.Branches) == 0 {
			return nil, missing()
		}
	}
	list, err := c.collection(source.ModelId)
	if err != nil {
		return nil, err
	}
	current, err := c.actions(source, false)
	if err != nil {
		return nil, err
	}
	var previous []string
	if historyID != "" {
		previous, err = c.actions(source, true)
		if err != nil {
			return nil, err
		}
	}
	page, size := f.GetPage(), f.GetPageSize()
	if page == 0 {
		page = 1
	}
	if size == 0 {
		size = 20
	}
	if page < 1 || page > 1_000_000 || !slices.Contains([]int32{20, 50, 100}, size) {
		return nil, invalid("page")
	}
	title, ok := d.Text(f.GetTitle(), false, 150)
	if !ok {
		return nil, invalid("filter.title")
	}
	label, ok := d.Text(f.GetVersionLabel(), false, 64)
	if !ok {
		return nil, invalid("filter.versionLabel")
	}
	cat := ""
	if f.GetCategory() != 0 {
		if _, ok := pb.MaterialCategory_name[int32(f.GetCategory())]; !ok {
			return nil, invalid("filter.category")
		}
		cat = category(f.GetCategory())
	}
	var from, until *time.Time
	if f.GetUpdatedFrom() != nil {
		t := f.UpdatedFrom.AsTime()
		from = &t
	}
	if f.GetUpdatedUntil() != nil {
		t := f.UpdatedUntil.AsTime()
		if from != nil && !from.Before(t) {
			return nil, invalid("filter.updatedUntil")
		}
		until = &t
	}
	where := versionFrom + ` AND ($2='' OR v.category=$2) AND strpos(lower(v.title),lower($3))>0
        AND strpos(lower(coalesce(v.version_label,'')),lower($4))>0 AND ($5::timestamptz IS NULL OR v.created_at>=$5)
        AND ($6::timestamptz IS NULL OR v.created_at<$6)
        AND (CASE WHEN $7='' THEN m.current_revision_id=v.id ELSE m.id=nullif($7,'')::uuid END)`
	order := " ORDER BY m.updated_at DESC,m.id"
	if historyID != "" {
		order = " ORDER BY v.revision_no DESC"
	}
	args := []any{source.ModelId, cat, title, label, from, until, historyID}
	if err = c.row("SELECT count(*)"+where, args...).Scan(&list.Total); err != nil {
		return nil, err
	}
	if historyID != "" && list.Total == 0 {
		return nil, missing()
	}
	rows, err := c.tx.QueryContext(c.ctx, versionColumns+where+order+" LIMIT $8 OFFSET $9", append(args, size, (page-1)*size)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		x, err := readVersion(rows)
		if err != nil {
			return nil, err
		}
		actions := current
		if !x.Current {
			actions = previous
		}
		for _, action := range actions {
			if action != a.MaterialPreview || x.Previewable {
				x.AllowedActions = append(x.AllowedActions, action)
			}
		}
		if historyID == "" {
			x.Actor = nil
			x.ChangedFields = nil
			x.ChangeNote = nil
		}
		x.Cover = x.Current && list.GetCoverAssetId() == x.AssetId
		if x.External && management && c.p.PermissionCode == a.MaterialManage {
			if u, e := url.Parse(x.link); e == nil {
				labels := strings.Split(u.Hostname(), ".")
				x.MaskedHost = proto.String("***." + labels[len(labels)-1])
			}
		}
		list.Items = append(list.Items, x.MaterialRow)
	}
	return list, rows.Err()
}

func (s *Service) ListPreviewMaterials(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListPreviewMaterialsRequest)
	list, err := request(ctx, v, p).list(r.Source, r.Filter, "")
	return &pb.ListPreviewMaterialsResponse{List: list}, err
}
func (s *Service) ListDownloadMaterials(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListDownloadMaterialsRequest)
	list, err := request(ctx, v, p).list(r.Source, r.Filter, "")
	return &pb.ListDownloadMaterialsResponse{List: list}, err
}
func (s *Service) ListVersionedMaterials(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListVersionedMaterialsRequest)
	list, err := request(ctx, v, p).list(r.Source, r.Filter, "")
	return &pb.ListVersionedMaterialsResponse{List: list}, err
}
func (s *Service) ListMaterialVersions(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListMaterialVersionsRequest)
	if !valid(r.AssetId) {
		return nil, invalid("assetId")
	}
	list, err := request(ctx, v, p).list(r.Source, &pb.MaterialFilter{Page: r.Page, PageSize: r.PageSize}, r.AssetId)
	return &pb.ListMaterialVersionsResponse{List: list}, err
}
func (s *Service) ListManagedMaterials(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListManagedMaterialsRequest)
	list, err := request(ctx, v, p).list(&pb.MaterialSource{Source: "L1", ModelId: r.ModelId}, r.Filter, "")
	return &pb.ListManagedMaterialsResponse{List: list}, err
}
func (s *Service) ListDeletableMaterials(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ListDeletableMaterialsRequest)
	list, err := request(ctx, v, p).list(&pb.MaterialSource{Source: "L1", ModelId: r.ModelId}, r.Filter, "")
	return &pb.ListDeletableMaterialsResponse{List: list}, err
}
