package material

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type delivery struct {
	id, proof, state string
	source           *pb.MaterialSource
	target           *pb.MaterialTarget
	history          bool
	expires          time.Time
	next             int32
}

// The database and the receipt retain no usable tickets. An identical start
// operation on this process can reproduce its opaque ticket after a lost reply.
func (s *Service) ticket(id string) string {
	mac := hmac.New(sha256.New, s.ticketKey[:])
	mac.Write([]byte(id))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (c call) authorization(d *delivery) (version, error) {
	src := d.source
	if src == nil || !valid(src.ModelId) || src.Source == "L1" && src.SourceDeviceId != nil {
		return version{}, invalid("source")
	}
	if err := c.exec(`SELECT pg_advisory_xact_lock_shared(hashtextextended('catalog',71204))`); err != nil {
		return version{}, err
	}
	var model string
	if err := c.row(`SELECT id FROM device_models WHERE id=$1 AND deleted_at IS NULL FOR SHARE`, src.ModelId).Scan(&model); err != nil {
		return version{}, inaccessible(err)
	}
	relation := ""
	if src.Source == "L2" {
		if !valid(src.GetSourceDeviceId()) {
			return version{}, invalid("source.sourceDeviceId")
		}
		var membership, seq int64
		err := c.row(`SELECT membership_version,coalesce((SELECT max(started_seq) FROM device_link_intervals WHERE device_id=d.id),0)
                FROM devices d WHERE id=$1 AND model_id=$2 AND deleted_at IS NULL FOR SHARE OF d`,
			src.GetSourceDeviceId(), model).Scan(&membership, &seq)
		if err != nil {
			return version{}, inaccessible(err)
		}
		relation = fmt.Sprintf("%s/%d/%d", src.GetSourceDeviceId(), membership, seq)
	}
	plan, err := c.access(src, c.p.PermissionCode, d.history)
	if err != nil {
		return version{}, err
	}
	sources := credentials(plan, relation)
	if len(sources) == 0 {
		return version{}, missing()
	}
	if d.proof == "" {
		d.proof = sources[0]
	} else if !slices.Contains(sources, d.proof) {
		return version{}, conflict("DELIVERY_EXPIRED")
	}
	return c.revision(model, d.target, d.history, true)
}
func (c call) delivery(id, ticket string) (delivery, error) {
	d := delivery{id: id, source: &pb.MaterialSource{}, target: &pb.MaterialTarget{}}
	if !valid(id) || len(ticket) != 43 {
		return d, invalid("ticket")
	}
	err := c.row(`SELECT source,source_device_id,model_id,asset_id,revision_id,asset_version,historical,source_digest,expires_at,state,next_part
        FROM device_material_deliveries WHERE id=$1 AND actor_id=$2 AND session_digest=$3 AND action=$4 AND ticket_digest=$5 FOR UPDATE`,
		id, c.p.Subject.ID, in.SessionKey(c.ctx), c.p.PermissionCode, digest([]byte(ticket))).
		Scan(&d.source.Source, &d.source.SourceDeviceId, &d.source.ModelId, &d.target.AssetId, &d.target.RevisionId, &d.target.ExpectedVersion,
			&d.history, &d.proof, &d.expires, &d.state, &d.next)
	if err != nil {
		return d, inaccessible(err)
	}
	if !time.Now().Before(d.expires) || d.state == "EXPIRED" {
		return d, conflict("DELIVERY_EXPIRED")
	}
	return d, nil
}
func (s *Service) startDelivery(c call, r writeRequest, src *pb.MaterialSource, target *pb.MaterialTarget, history bool) (*pb.Receipt, *pb.MaterialDelivery, error) {
	op, err := c.start(r, "")
	if err != nil {
		return nil, nil, err
	}
	d := delivery{id: uuid.NewString(), source: src, target: target, history: history, expires: c.deadline()}
	if op.replay {
		d, err = c.delivery(op.Target, s.ticket(op.Target))
		if err != nil {
			return nil, nil, err
		}
		if d.state != "ACTIVE" {
			return nil, nil, conflict("DELIVERY_EXPIRED")
		}
	}
	x, err := c.authorization(&d)
	if err != nil {
		return nil, nil, err
	}
	result := &pb.MaterialDelivery{DeliveryId: d.id, Ticket: s.ticket(d.id), RevisionId: x.RevisionId, ExpiresAt: timestamppb.New(d.expires), External: x.External}
	if c.p.PermissionCode == a.MaterialPreview {
		if !x.Previewable {
			return nil, nil, conflict("CONTENT_REJECTED")
		}
		err = c.row(`SELECT count(*) FROM device_material_objects WHERE upload_id=$1 AND kind='PREVIEW'`, x.object).Scan(&result.Pages)
	} else if !x.External {
		err = c.row(`SELECT u.file_name,o.parts,o.sha256,o.size_bytes FROM device_material_objects o JOIN device_material_uploads u ON u.id=o.upload_id
            WHERE o.upload_id=$1 AND o.kind='ORIGINAL'`, x.object).Scan(&result.FileName, &result.Parts, &result.Sha256, &result.Size)
	}
	if err != nil {
		return nil, nil, err
	}
	if !op.replay {
		err = c.exec(`INSERT INTO device_material_deliveries(id,ticket_digest,actor_id,session_digest,action,source,source_device_id,
            source_digest,model_id,asset_id,asset_version,revision_id,historical,expires_at)
            VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
			d.id, digest([]byte(result.Ticket)), c.p.Subject.ID, in.SessionKey(c.ctx), c.p.PermissionCode, src.Source, src.SourceDeviceId,
			d.proof, src.ModelId, x.AssetId, x.Version, x.RevisionId, history, d.expires)
		if err != nil {
			return nil, nil, err
		}
	}
	rec, err := c.finish(op, d.id, x.Version, "device.delivery", "START")
	in.Result(c.ctx).ItemID = x.RevisionId
	return rec, result, err
}

func (s *Service) StartMaterialPreview(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.StartMaterialPreviewRequest)
	rec, result, err := s.startDelivery(request(ctx, v, p), r, r.Source, r.Target, r.Historical)
	return &pb.StartMaterialPreviewResponse{Receipt: rec, Delivery: result}, err
}
func (s *Service) StartMaterialDownload(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.StartMaterialDownloadRequest)
	rec, result, err := s.startDelivery(request(ctx, v, p), r, r.Source, r.Target, r.Historical)
	return &pb.StartMaterialDownloadResponse{Receipt: rec, Delivery: result}, err
}

type partRequest struct {
	id, ticket       string
	page, part       int32
	external, cancel bool
}
type partResult struct {
	receipt  *pb.Receipt
	chunk    *pb.MaterialChunk
	external *string
}

func (c call) readDelivery(r writeRequest, req partRequest) (partResult, error) {
	var result partResult
	op, err := c.start(r, "")
	if err != nil {
		return result, err
	}
	d, err := c.delivery(req.id, req.ticket)
	if err != nil {
		return result, err
	}
	in.Result(c.ctx).TargetType = "device.delivery"
	in.Result(c.ctx).TargetID = d.id
	in.Result(c.ctx).ItemID = d.target.RevisionId
	// A cancellation, including a retry, requires the same live source and
	// revision as a read. Losing access must not record a voluntary cancellation.
	x, err := c.authorization(&d)
	if err != nil {
		return result, err
	}
	summary := "PART"
	next, state := d.next, d.state
	if req.cancel {
		summary, state = "CANCELLED", "CANCELLED"
	} else if d.state == "CANCELLED" || d.state == "COMPLETED" && !op.replay {
		return result, conflict("DELIVERY_EXPIRED")
	} else if req.external {
		if !x.External || c.p.PermissionCode != a.MaterialDownload {
			return result, invalid("openExternal")
		}
		result.external = &x.link
		summary, state = "OPEN_EXTERNAL", "COMPLETED"
	} else {
		if req.part < 1 || x.External {
			return result, invalid("part")
		}
		kind := "ORIGINAL"
		chunk := &pb.MaterialChunk{DeliveryId: d.id, RevisionId: x.RevisionId, Part: req.part, MediaType: x.MediaType}
		if c.p.PermissionCode == a.MaterialPreview {
			if req.page < 1 {
				return result, invalid("read.page")
			}
			kind = "PREVIEW"
			chunk.Page = &req.page
			chunk.MediaType = "image/jpeg"
		} else if req.part > d.next {
			return result, invalid("part")
		}
		var data []byte
		err = c.row(`SELECT o.parts,o.sha256,o.width,o.height,p.data FROM device_material_objects o
            JOIN device_material_parts p USING(upload_id,kind,page)
            WHERE o.upload_id=$1 AND o.kind=$2 AND o.page=$3 AND p.part=$4`, x.object, kind, req.page, req.part).
			Scan(&chunk.Parts, &chunk.ObjectSha256, &chunk.Width, &chunk.Height, &data)
		if err != nil {
			return result, inaccessible(err)
		}
		if len(data) == 0 || len(data) > partLimit || req.part > chunk.Parts {
			return result, fail("DEPENDENCY_UNAVAILABLE")
		}
		chunk.Sha256 = digest(data)
		chunk.ContentBase64 = base64.StdEncoding.EncodeToString(data)
		clear(data)
		result.chunk = chunk
		if kind == "ORIGINAL" {
			if req.part == d.next {
				next++
			}
			if req.part == chunk.Parts {
				summary, state = "COMPLETE", "COMPLETED"
			}
		} else if req.part == chunk.Parts {
			summary = "PAGE_END"
		}
	}
	if !time.Now().Before(d.expires) {
		return partResult{}, conflict("DELIVERY_EXPIRED")
	}
	if !op.replay && (next != d.next || state != d.state) {
		if err = c.exec(`UPDATE device_material_deliveries SET state=$2,next_part=$3 WHERE id=$1`, d.id, state, next); err != nil {
			return partResult{}, err
		}
	}
	result.receipt, err = c.finish(op, d.id, x.Version, "device.delivery", summary)
	audit := in.Result(c.ctx)
	audit.ItemID = x.RevisionId
	audit.Count = int64(req.part)
	return result, err
}
func (s *Service) ReadMaterialPreview(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ReadMaterialPreviewRequest)
	if !r.GetCancel() && r.GetRead() == nil {
		return nil, invalid("read")
	}
	result, err := request(ctx, v, p).readDelivery(r, partRequest{id: r.DeliveryId, ticket: r.Ticket, cancel: r.GetCancel(), page: r.GetRead().GetPage(), part: r.GetRead().GetPart()})
	return &pb.ReadMaterialPreviewResponse{Receipt: result.receipt, Chunk: result.chunk, Cancelled: r.GetCancel()}, err
}
func (s *Service) ReadMaterialPart(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	r := m.(*pb.ReadMaterialPartRequest)
	if !r.GetCancel() && !r.GetOpenExternal() && r.GetPart() < 1 {
		return nil, invalid("part")
	}
	result, err := request(ctx, v, p).readDelivery(r, partRequest{id: r.DeliveryId, ticket: r.Ticket, cancel: r.GetCancel(), external: r.GetOpenExternal(), part: r.GetPart()})
	return &pb.ReadMaterialPartResponse{Receipt: result.receipt, Chunk: result.chunk, ExternalUrl: result.external, Cancelled: r.GetCancel()}, err
}
