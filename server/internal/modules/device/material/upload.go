package material

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

const partLimit = 128 << 10

var formats = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp",
	".pdf":  "application/pdf",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
}

func checkFile(name, mime string, size int64, checksum string) error {
	n, ok := d.Text(name, true, 255)
	if !ok || n != name || strings.ContainsAny(name, "/\\:") || strings.HasPrefix(name, ".") {
		return invalid("fileName")
	}
	if mime == "" || formats[strings.ToLower(path.Ext(name))] != mime {
		return conflict("CONTENT_REJECTED")
	}
	if size < 1 || size > 20<<20 || strings.HasPrefix(mime, "image/") && size > 8<<20 {
		return invalid("size")
	}
	if _, err := hex.DecodeString(checksum); len(checksum) != 64 || err != nil || strings.ToLower(checksum) != checksum {
		return invalid("sha256")
	}
	return nil
}

type upload struct {
	*pb.MaterialUpload
	model *pb.ModelTarget
	mime  string
}

func (c call) upload(id string, lock bool) (upload, error) {
	if !valid(id) {
		return upload{}, invalid("uploadId")
	}
	q := `SELECT id,model_id,model_version,catalog_stamp,source_digest,file_name,media_type,size_bytes,sha256,
        state,next_part,received_bytes,expires_at,reason_code,coalesce(asset_id::text,''),coalesce(asset_version,0),coalesce(revision_id::text,'')
        FROM device_material_uploads WHERE id=$1 AND actor_id=$2 AND session_digest=$3`
	if lock {
		q += " FOR UPDATE"
	}
	var result pb.MaterialUpload
	var model pb.ModelTarget
	var replacement pb.MaterialTarget
	var mime, source string
	var deadline time.Time
	err := c.row(q, id, c.p.Subject.ID, in.SessionKey(c.ctx)).Scan(&result.UploadId, &result.ModelId, &model.ExpectedVersion, &model.CatalogStamp,
		&source, &result.FileName, &mime, &result.Size, &result.Sha256, &result.State, &result.NextPart, &result.ReceivedBytes,
		&deadline, &result.ReasonCode, &replacement.AssetId, &replacement.ExpectedVersion, &replacement.RevisionId)
	if err != nil {
		return upload{}, inaccessible(err)
	}
	if !slices.Contains(credentials(c.p, ""), source) {
		return upload{}, missing()
	}
	model.ModelId = result.ModelId
	result.ExpiresAt = timestamppb.New(deadline)
	if replacement.AssetId != "" {
		result.Replacement = &replacement
	}
	if !time.Now().Before(deadline) && slices.Contains([]string{"RECEIVING", "READY", "CHECKING"}, result.State) {
		result.State = "EXPIRED"
		result.ReasonCode = proto.String("TASK_EXPIRED")
	}
	return upload{&result, &model, mime}, nil
}
func (s *Service) BeginMaterialUpload(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.BeginMaterialUploadRequest)
	if err := checkFile(r.FileName, r.MediaType, r.Size, r.Sha256); err != nil {
		return nil, err
	}
	op, err := c.start(r, "")
	if err != nil {
		return nil, err
	}
	id := op.Target
	if !op.replay {
		model := r.Model.GetModelId()
		if err = c.checkModel(model, r.Model, true); err != nil {
			return nil, err
		}
		if r.Replacement != nil {
			if _, err = c.current(model, r.Replacement, true); err != nil {
				return nil, err
			}
		}
		if err = c.db.Lock("material:uploads:" + p.Subject.ID); err != nil {
			return nil, err
		}
		var count int
		if err = c.row(`SELECT count(*) FROM device_material_uploads WHERE actor_id=$1 AND state IN ('RECEIVING','CHECKING','READY')
            AND expires_at>clock_timestamp()`, p.Subject.ID).Scan(&count); err != nil {
			return nil, err
		}
		if count >= 3 {
			return nil, fail("RATE_LIMITED")
		}
		sources := credentials(p, "")
		if len(sources) == 0 {
			return nil, fail("FORBIDDEN")
		}
		id = uuid.NewString()
		err = c.exec(`INSERT INTO device_material_uploads(id,model_id,actor_id,session_digest,source_digest,model_version,catalog_stamp,
            asset_id,asset_version,revision_id,file_name,media_type,size_bytes,sha256)
            VALUES($1,$2,$3,$4,$5,$6,$7,nullif($8,'')::uuid,nullif($9::bigint,0),nullif($10,'')::uuid,$11,$12,$13,$14)`,
			id, model, p.Subject.ID, in.SessionKey(ctx), sources[0], r.Model.ExpectedVersion, r.Model.CatalogStamp,
			r.Replacement.GetAssetId(), r.Replacement.GetExpectedVersion(), r.Replacement.GetRevisionId(), r.FileName, r.MediaType, r.Size, r.Sha256)
		if err != nil {
			return nil, err
		}
	}
	u, err := c.upload(id, false)
	if err != nil {
		return nil, err
	}
	rec, err := c.finish(op, id, 1, "device.upload", "START")
	return &pb.BeginMaterialUploadResponse{Receipt: rec, Upload: u.MaterialUpload}, err
}

func (s *Service) GetMaterialUpload(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	u, err := request(ctx, v, p).upload(m.(*pb.GetMaterialUploadRequest).UploadId, false)
	return &pb.GetMaterialUploadResponse{Upload: u.MaterialUpload}, err
}

func (s *Service) PutMaterialPart(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.PutMaterialPartRequest)
	if r.Part < 1 {
		return nil, invalid("part")
	}
	chunk, err := base64.StdEncoding.Strict().DecodeString(r.ContentBase64)
	if err != nil || len(chunk) < 1 || len(chunk) > partLimit || base64.StdEncoding.EncodeToString(chunk) != r.ContentBase64 {
		return nil, invalid("contentBase64")
	}
	if digest(chunk) != r.Sha256 {
		return nil, conflict("CONTENT_REJECTED")
	}
	op, err := c.start(r, "")
	if err != nil {
		return nil, err
	}
	u, err := c.upload(r.UploadId, true)
	if err != nil {
		return nil, err
	}
	if !op.replay {
		if u.State != "RECEIVING" || r.Part > u.NextPart {
			return nil, conflict("UPLOAD_INCOMPLETE")
		}
		if r.Part < u.NextPart {
			var stored []byte
			err = c.row(`SELECT data FROM device_material_parts WHERE upload_id=$1 AND kind='ORIGINAL' AND page=0 AND part=$2`, u.UploadId, r.Part).Scan(&stored)
			if err != nil {
				return nil, err
			}
			if digest(stored) != r.Sha256 {
				return nil, conflict("CONTENT_REJECTED")
			}
		} else {
			if u.ReceivedBytes+int64(len(chunk)) > u.Size {
				return nil, invalid("size")
			}
			if err = c.exec(`INSERT INTO device_material_parts(upload_id,kind,page,part,data) VALUES ($1,'ORIGINAL',0,$2,$3)`, u.UploadId, r.Part, chunk); err != nil {
				return nil, err
			}
			if err = c.exec(`UPDATE device_material_uploads SET received_bytes=received_bytes+$2,next_part=next_part+1 WHERE id=$1`, u.UploadId, len(chunk)); err != nil {
				return nil, err
			}
			u.NextPart++
		}
	}
	rec, err := c.finish(op, u.UploadId, int64(r.Part), "device.upload", "PART")
	return &pb.PutMaterialPartResponse{Receipt: rec, NextPart: u.NextPart}, err
}

func (s *Service) PrepareMaterialUpload(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.PrepareMaterialUploadRequest)
	var reply pb.PrepareMaterialUploadResponse
	var report *failureReport
	err := in.RunModule(ctx, true, func(v in.View, p in.Plan) error {
		c := request(ctx, v, p)
		op, err := c.start(r, "")
		if err != nil {
			return err
		}
		u, err := c.upload(r.UploadId, true)
		if err != nil {
			return err
		}
		if !op.replay {
			if r.Sha256 != u.Sha256 {
				return conflict("CONTENT_REJECTED")
			}
			if u.State != "RECEIVING" || u.NextPart != r.Parts+1 || u.ReceivedBytes != u.Size {
				return conflict("UPLOAD_INCOMPLETE")
			}
			if err = c.exec(`UPDATE device_material_uploads SET state='CHECKING' WHERE id=$1`, u.UploadId); err != nil {
				return err
			}
			u.State = "CHECKING"
			// Register before commit so even a worker already awake can audit a
			// validation failure. Never retain the request body or a file here.
			report = &failureReport{ctx: in.TaskContext(ctx), operation: r.OperationId}
			id := u.UploadId
			report.expires = time.AfterFunc(time.Until(u.ExpiresAt.AsTime()), func() { s.reports.CompareAndDelete(id, report) })
			s.reports.Store(id, report)
		}
		reply.Upload = u.MaterialUpload
		reply.Receipt, err = c.finish(op, u.UploadId, int64(u.NextPart), "device.upload", "CHECKING")
		return err
	})
	if err != nil {
		if report != nil {
			report.expires.Stop()
			s.reports.CompareAndDelete(r.UploadId, report)
		}
		return nil, err
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return &reply, nil
}

func (s *Service) CancelMaterialUpload(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	c := request(ctx, v, p)
	r := m.(*pb.CancelMaterialUploadRequest)
	op, err := c.start(r, "")
	if err != nil {
		return nil, err
	}
	u, err := c.upload(r.UploadId, true)
	if err != nil {
		return nil, err
	}
	if !op.replay && u.State != "CANCELLED" {
		if !slices.Contains([]string{"RECEIVING", "CHECKING", "READY"}, u.State) {
			return nil, conflict("TASK_EXPIRED")
		}
		if err = c.exec(`UPDATE device_material_uploads SET state='CANCELLED' WHERE id=$1`, u.UploadId); err != nil {
			return nil, err
		}
	}
	rec, err := c.finish(op, u.UploadId, int64(u.NextPart), "device.upload", "CANCELLED")
	if err == nil {
		s.takeReport(u.UploadId)
	}
	return &pb.CancelMaterialUploadResponse{Receipt: rec}, err
}
