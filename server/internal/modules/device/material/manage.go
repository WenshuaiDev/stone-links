package material

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

var hostPart = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var hostSuffix = regexp.MustCompile(`^[a-z]{2,63}$`)
var credentialParam = regexp.MustCompile(`(?i)(token|sign|credential|authorization|secret|password|session|auth|expires|accesskey|apikey|privatekey|policy|^key$|^sig$|^jwt$|^exp$|^se$|^xamz|^xgoog)`)

// External URLs are data. The server never resolves names, follows redirects
// or fetches documents. Limit the hostname to public-style DNS names.
func externalURL(raw string) bool {
	text, ok := d.Text(raw, true, 2048)
	if !ok || text != raw || strings.ContainsAny(raw, "\\ ") || !strings.HasPrefix(raw, "https://") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.Host == "" || u.Hostname() == "" || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	if strings.HasSuffix(u.Host, ":") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return false
	}
	host := strings.ToLower(u.Hostname())
	labels := strings.Split(host, ".")
	if len(labels) < 2 || len(host) > 253 || net.ParseIP(host) != nil || !hostSuffix.MatchString(labels[len(labels)-1]) {
		return false
	}
	for _, s := range labels {
		if !hostPart.MatchString(s) || s == "localhost" {
			return false
		}
	}
	for _, suffix := range []string{"local", "localdomain", "internal", "intranet", "home", "lan", "corp", "arpa", "invalid", "onion", "test", "example", "nip.io", "sslip.io", "localtest.me"} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return false
		}
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for k, values := range query {
		normal := strings.Map(func(r rune) rune {
			if unicode.IsLetter(r) {
				return r
			}
			return -1
		}, k)
		if credentialParam.MatchString(normal) || strings.IndexFunc(k, unicode.IsControl) >= 0 {
			return false
		}
		for _, v := range values {
			if strings.IndexFunc(v, unicode.IsControl) >= 0 || strings.HasPrefix(strings.ToLower(v), "bearer ") {
				return false
			}
		}
	}
	return true
}

type change struct {
	before       version
	collection   *pb.MaterialList
	object, link string
	fields       []string
	differences  []*pb.Difference
}

func (x *change) diff(key, old, next string) {
	if old != next {
		x.fields = append(x.fields, key)
		x.differences = append(x.differences, &pb.Difference{Field: key, Before: old, After: next})
	}
}
func (c call) checkChange(r *pb.PreviewMaterialChangeRequest, lock bool) (change, error) {
	var x change
	model := r.Model.GetModelId()
	if err := c.checkModel(model, r.Model, lock); err != nil {
		return x, err
	}
	meta := r.Metadata
	if meta == nil || meta.Category < 1 || meta.Category > 8 {
		return x, invalid("metadata.category")
	}
	title, ok := d.Text(meta.Title, true, 150)
	if !ok {
		return x, invalid("metadata.title")
	}
	label, ok := d.Text(meta.GetVersionLabel(), false, 64)
	if !ok {
		return x, invalid("metadata.versionLabel")
	}
	note, ok := d.Text(meta.GetNote(), false, 500)
	if !ok {
		return x, invalid("metadata.note")
	}
	changeNote, ok := d.Text(r.GetChangeNote(), r.Replacement != nil, 500)
	if !ok {
		return x, invalid("changeNote")
	}
	meta.Title, meta.VersionLabel, meta.Note = title, optional(label), optional(note)
	r.ChangeNote = optional(changeNote)
	var err error
	x.collection, err = c.collection(model)
	if err != nil {
		return x, err
	}
	var old *pb.MaterialMetadata
	var oldCategory string
	if r.Replacement != nil {
		x.before, err = c.current(model, r.Replacement, lock)
		if err != nil {
			return x, err
		}
		old = x.before.Metadata
		oldCategory = category(old.Category)
		if x.collection.GetCoverAssetId() == x.before.AssetId && category(meta.Category) != "IMAGE" {
			return x, conflict("CONTENT_REJECTED")
		}
	}
	x.diff("title", old.GetTitle(), title)
	x.diff("category", oldCategory, category(meta.Category))
	x.diff("versionLabel", old.GetVersionLabel(), label)
	x.diff("note", old.GetNote(), note)
	var mime string
	switch value := r.Content.(type) {
	case *pb.PreviewMaterialChangeRequest_UploadId:
		u, err := c.upload(value.UploadId, lock)
		if err != nil {
			return x, err
		}
		if u.State != "READY" {
			return x, conflict("UPLOAD_INCOMPLETE")
		}
		if !proto.Equal(u.model, r.Model) || !proto.Equal(u.Replacement, r.Replacement) {
			return x, conflict("ASSET_VERSION_CHANGED")
		}
		x.object, mime = u.UploadId, u.mime
		x.diff("content", "", "已校验的本地文件")
	case *pb.PreviewMaterialChangeRequest_ExternalUrl:
		if !externalURL(value.ExternalUrl) {
			return x, invalid("externalUrl")
		}
		x.link = value.ExternalUrl
		if x.link != x.before.link {
			x.diff("content", "", "外部链接")
		}
	case *pb.PreviewMaterialChangeRequest_KeepContent:
		if !value.KeepContent || r.Replacement == nil {
			return x, invalid("keepContent")
		}
		x.object, x.link, mime = x.before.object, x.before.link, x.before.MediaType
	default:
		return x, invalid("content")
	}
	if len(x.fields) == 0 {
		return x, invalid("metadata")
	}
	if category(meta.Category) == "IMAGE" && !strings.HasPrefix(mime, "image/") || category(meta.Category) == "SOFTWARE" && x.link == "" {
		return x, conflict("CONTENT_REJECTED")
	}
	return x, nil
}

type frozen struct {
	Actor, Session, Action, Access string
	Expires                        time.Time
	Collection                     int64
	Input                          []byte
}

func (s *Service) preview(c call, input proto.Message, version int64, diff []*pb.Difference) (*pb.Preview, error) {
	keys := credentials(c.p, "")
	if len(keys) == 0 || in.SessionKey(c.ctx) == "" {
		return nil, fail("FORBIDDEN")
	}
	encoded, err := proto.MarshalOptions{Deterministic: true}.Marshal(input)
	if err != nil {
		return nil, err
	}
	until := c.deadline()
	raw, err := json.Marshal(frozen{c.p.Subject.ID, in.SessionKey(c.ctx), c.p.PermissionCode, keys[0], until, version, encoded})
	if err != nil {
		return nil, err
	}
	token := uuid.NewString()
	if time.Until(until) < time.Millisecond {
		return nil, stale()
	}
	if err = s.cache.Set(c.ctx, "device:material:"+token, raw, time.Until(until)).Err(); err != nil {
		return nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	return &pb.Preview{PreviewToken: token, Summary: digest(raw), Changes: diff, ExpiresAt: timestamppb.New(until),
		Warnings: []string{"变更影响所有关联此型号的设备。"}}, nil
}
func (s *Service) thaw(c call, token, summary string, out proto.Message) (int64, error) {
	if !valid(token) || summary == "" {
		return 0, invalid("previewToken")
	}
	raw, err := s.cache.Get(c.ctx, "device:material:"+token).Bytes()
	if errors.Is(err, redis.Nil) {
		return 0, stale()
	}
	var f frozen
	if err != nil || json.Unmarshal(raw, &f) != nil {
		return 0, fail("DEPENDENCY_UNAVAILABLE")
	}
	if digest(raw) != summary || f.Actor != c.p.Subject.ID || f.Session != in.SessionKey(c.ctx) || f.Action != c.p.PermissionCode ||
		!time.Now().Before(f.Expires) || !slices.Contains(credentials(c.p, ""), f.Access) {
		return 0, stale()
	}
	if err = proto.Unmarshal(f.Input, out); err != nil {
		return 0, fail("DEPENDENCY_UNAVAILABLE")
	}
	return f.Collection, nil
}
func (s *Service) PreviewMaterialChange(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.PreviewMaterialChangeRequest)
	x, err := c.checkChange(r, false)
	if err != nil {
		return nil, err
	}
	preview, err := s.preview(c, r, x.collection.CollectionVersion, x.differences)
	return &pb.PreviewMaterialChangeResponse{Preview: preview}, err
}
func (c call) updateCollection(model, cover string, old int64) error {
	result, err := c.tx.ExecContext(c.ctx, `INSERT INTO device_material_collections(model_id,cover_asset_id,version)
        VALUES($1,nullif($2,'')::uuid,$3::bigint+1) ON CONFLICT (model_id) DO UPDATE
        SET cover_asset_id=excluded.cover_asset_id,version=excluded.version WHERE device_material_collections.version=$3::bigint`, model, cover, old)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return conflict("ASSET_VERSION_CHANGED")
	}
	return nil
}
func (s *Service) SaveModelMaterial(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.SaveModelMaterialRequest)
	op, err := c.start(r, r.PreviewToken)
	if err != nil {
		return nil, err
	}
	if op.replay {
		var revision string
		err = c.row(`SELECT id FROM device_material_versions WHERE actor_id=$1 AND operation_id=$2`, op.Actor, op.ID).Scan(&revision)
		return &pb.SaveModelMaterialResponse{Receipt: receipt(op.Operation), RevisionId: revision}, inaccessible(err)
	}
	var input pb.PreviewMaterialChangeRequest
	collection, err := s.thaw(c, r.PreviewToken, r.Summary, &input)
	if err != nil {
		return nil, err
	}
	x, err := c.checkChange(&input, true)
	if err != nil {
		return nil, err
	}
	if x.collection.CollectionVersion != collection {
		return nil, stale()
	}
	model, asset, revision := input.Model.ModelId, input.Replacement.GetAssetId(), uuid.NewString()
	number := input.Replacement.GetExpectedVersion() + 1
	if input.GetUploadId() != "" {
		if err = c.exec(`UPDATE device_material_uploads SET state='PUBLISHED' WHERE id=$1`, x.object); err != nil {
			return nil, err
		}
	}
	if asset == "" {
		asset = uuid.NewString()
		err = c.exec(`INSERT INTO device_materials(id,model_id,current_revision_id) VALUES($1,$2,$3)`, asset, model, revision)
	} else {
		err = c.exec(`UPDATE device_materials SET current_revision_id=$2,version=version+1,updated_at=clock_timestamp() WHERE id=$1`, asset, revision)
	}
	if err != nil {
		return nil, err
	}
	meta := input.Metadata
	cover := x.collection.GetCoverAssetId()
	if category(meta.Category) == "IMAGE" && cover == "" {
		var first bool
		if err = c.row(`SELECT NOT EXISTS(SELECT FROM device_material_versions WHERE model_id=$1 AND category='IMAGE')`, model).Scan(&first); err != nil {
			return nil, err
		}
		if first {
			cover = asset
		}
	}
	err = c.exec(`INSERT INTO device_material_versions(id,asset_id,model_id,revision_no,title,category,version_label,note,change_note,
        changed_fields,actor_id,actor_name,operation_id,request_id,object_id,external_url)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,string_to_array($10,','),$11,$12,$13,$14,nullif($15,'')::uuid,nullif($16,''))`,
		revision, asset, model, number, meta.Title, category(meta.Category), meta.VersionLabel, meta.Note, input.ChangeNote, strings.Join(x.fields, ","),
		op.Actor, c.actorName(), op.ID, op.Request, x.object, x.link)
	if err != nil {
		return nil, err
	}
	if err = c.updateCollection(model, cover, collection); err != nil {
		return nil, err
	}
	rec, err := c.finish(op, asset, number, "device.material", strings.Join(x.fields, ","))
	return &pb.SaveModelMaterialResponse{Receipt: rec, RevisionId: revision}, err
}

func (s *Service) SetModelCover(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.SetModelCoverRequest)
	op, err := c.start(r, "")
	if err != nil {
		return nil, err
	}
	model := r.Model.GetModelId()
	if !op.replay {
		if err = c.checkModel(model, r.Model, true); err != nil {
			return nil, err
		}
		list, err := c.collection(model)
		if err != nil {
			return nil, err
		}
		if list.CollectionVersion != r.CollectionVersion {
			return nil, conflict("ASSET_VERSION_CHANGED")
		}
		cover := ""
		if !r.GetClear() {
			x, err := c.current(model, r.GetCover(), true)
			if err != nil {
				return nil, err
			}
			if category(x.Metadata.Category) != "IMAGE" || !x.Previewable {
				return nil, conflict("CONTENT_REJECTED")
			}
			cover = x.AssetId
		}
		if cover == list.GetCoverAssetId() {
			return nil, invalid("cover")
		}
		if err = c.updateCollection(model, cover, r.CollectionVersion); err != nil {
			return nil, err
		}
	}
	rec, err := c.finish(op, model, r.CollectionVersion+1, "device.model", "cover")
	return &pb.SetModelCoverResponse{Receipt: rec}, err
}
func (s *Service) PreviewMaterialDeletion(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.PreviewMaterialDeletionRequest)
	reason, ok := d.Text(r.Reason, true, 256)
	if !ok {
		return nil, invalid("reason")
	}
	r.Reason = reason
	if err := c.checkModel(r.ModelId, nil, false); err != nil {
		return nil, err
	}
	x, err := c.current(r.ModelId, r.Target, false)
	if err != nil {
		return nil, err
	}
	list, err := c.collection(r.ModelId)
	if err != nil {
		return nil, err
	}
	changes := []*pb.Difference{{Field: "title", Before: x.Metadata.Title, After: "删除整份资料"},
		{Field: "revisions", Before: fmt.Sprintf("%d 个修订", x.RevisionNo), After: "全部停止交付"}}
	if list.GetCoverAssetId() == x.AssetId {
		changes = append(changes, &pb.Difference{Field: "cover", Before: "当前封面", After: "清除封面"})
	} else {
		changes = append(changes, &pb.Difference{Field: "cover", Before: "未设为封面", After: "封面不变"})
	}
	preview, err := s.preview(c, r, list.CollectionVersion, changes)
	return &pb.PreviewMaterialDeletionResponse{Preview: preview}, err
}
func (s *Service) DeleteModelMaterial(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.DeleteModelMaterialRequest)
	op, err := c.start(r, r.PreviewToken)
	if err != nil {
		return nil, err
	}
	if op.replay {
		return &pb.DeleteModelMaterialResponse{Receipt: receipt(op.Operation)}, nil
	}
	var req pb.PreviewMaterialDeletionRequest
	version, err := s.thaw(c, r.PreviewToken, r.Summary, &req)
	if err != nil {
		return nil, err
	}
	if err = c.checkModel(req.ModelId, nil, true); err != nil {
		return nil, err
	}
	x, err := c.current(req.ModelId, req.Target, true)
	if err != nil {
		return nil, err
	}
	list, err := c.collection(req.ModelId)
	if err != nil {
		return nil, err
	}
	if list.CollectionVersion != version {
		return nil, stale()
	}
	if err = c.exec(`UPDATE device_materials SET version=version+1,deleted_at=clock_timestamp(),deleted_by=$2,delete_reason=$3
        WHERE id=$1`, x.AssetId, op.Actor, req.Reason); err != nil {
		return nil, err
	}
	cover := list.GetCoverAssetId()
	if cover == x.AssetId {
		cover = ""
	}
	if err = c.updateCollection(req.ModelId, cover, version); err != nil {
		return nil, err
	}
	rec, err := c.finish(op, x.AssetId, x.Version+1, "device.material", "delete")
	return &pb.DeleteModelMaterialResponse{Receipt: rec}, err
}
