//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
)

func materialSetup(t *testing.T) (*coreDevice, *pb.ModelTarget) {
	t.Helper()
	c := coreSetup(t)
	c.allow(c.u, "资料维护与交付", a.ModelRead, a.MaterialManage, a.MaterialDelete, a.MaterialPreview, a.MaterialDownload, a.MaterialHistory)
	model := &pb.ModelTarget{ModelId: uuid.NewString(), ExpectedVersion: 1}
	c.exec(`INSERT INTO device_models(id,code,name,type_id,created_by,updated_by)
        VALUES(?,'MANUAL-01','资料验收',?,?,?)`, model.ModelId, c.DeviceTypeID, c.a.ID, c.a.ID)
	check(t, c.maintenance.Raw("SELECT catalog_stamp FROM device_model_view WHERE id=?", model.ModelId).Row().Scan(&model.CatalogStamp))
	return c, model
}

func TestDeviceMaterialRevisionRollbackAndDelivery(t *testing.T) {
	c, model := materialSetup(t)
	prepare := func(title string, previous *pb.MaterialTarget) *pb.SaveModelMaterialRequest {
		x := &pb.PreviewMaterialChangeRequest{Model: model, Metadata: &pb.MaterialMetadata{Category: pb.MaterialCategory_MATERIAL_CATEGORY_SOFTWARE, Title: title},
			Content: &pb.PreviewMaterialChangeRequest_ExternalUrl{ExternalUrl: "https://manuals.example.org/firmware"}}
		if previous != nil {
			x.Replacement = previous
			x.ChangeNote = proto.String("说明变动")
			x.Content = &pb.PreviewMaterialChangeRequest_KeepContent{KeepContent: true}
		}
		preview := c.call(c.member, x, "").(*pb.PreviewMaterialChangeResponse).Preview
		return &pb.SaveModelMaterialRequest{OperationId: uuid.NewString(), PreviewToken: preview.PreviewToken, Summary: preview.Summary}
	}
	start := prepare("配套软件", nil)
	restore := c.reject("audit_logs", "WHEN (NEW.result='SUCCESS')")
	c.call(c.member, start, "DEPENDENCY_UNAVAILABLE")
	restore()
	c.expectCount(0, "SELECT count(*) FROM device_materials")
	c.expectCount(0, "SELECT count(*) FROM device_material_versions")
	c.expectCount(0, "SELECT count(*) FROM device_operations WHERE operation_id=?", start.OperationId)
	first := c.call(c.member, start, "").(*pb.SaveModelMaterialResponse)
	replay := c.call(c.member, start, "").(*pb.SaveModelMaterialResponse)
	if !proto.Equal(replay, first) {
		t.Fatal("non-idempotent save")
	}
	id := first.Receipt.GetTargetId()
	target := &pb.MaterialTarget{AssetId: id, RevisionId: first.RevisionId, ExpectedVersion: 1}
	source := &pb.MaterialSource{Source: "L1", ModelId: model.ModelId}
	download := func(ref *pb.MaterialTarget, history bool) *pb.MaterialDelivery {
		return c.call(c.member, &pb.StartMaterialDownloadRequest{Source: source, Target: ref, OperationId: uuid.NewString(), Historical: history}, "").(*pb.StartMaterialDownloadResponse).Delivery
	}
	ticket := download(target, false)
	edit1 := prepare("配套软件修订", target)
	edit2 := prepare("其他变动", target)
	// BEFORE UPDATE of the current pointer and BEFORE INSERT of its target
	// are separate failure points within a single publication transaction.
	for _, table := range []string{"device_materials", "device_material_versions"} {
		restore = c.reject(table, "")
		c.call(c.member, edit1, "DEPENDENCY_UNAVAILABLE")
		restore()
		c.expectCount(1, "SELECT count(*) FROM device_materials WHERE id=? AND version=1 AND current_revision_id=?", id, first.RevisionId)
		c.expectCount(1, "SELECT count(*) FROM device_material_versions WHERE asset_id=?", id)
		c.expectCount(0, "SELECT count(*) FROM device_operations WHERE operation_id=?", edit1.OperationId)
		c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE operation_id=? AND result='SUCCESS'", edit1.OperationId)
		t.Logf("C09 failed write on %s retained original pointer and sole revision", table)
	}
	c.orderedWrites(c.member, edit1, c.member, edit2, "STATE_CONFLICT")
	c.expectCount(2, "SELECT count(*) FROM device_material_versions WHERE asset_id=?", id)
	deliver := func(d *pb.MaterialDelivery) *pb.ReadMaterialPartRequest {
		return &pb.ReadMaterialPartRequest{OperationId: uuid.NewString(), DeliveryId: d.DeliveryId, Ticket: d.Ticket, Action: &pb.ReadMaterialPartRequest_OpenExternal{OpenExternal: true}}
	}
	c.call(c.member, deliver(ticket), "STATE_CONFLICT")
	target.ExpectedVersion = 2
	history := download(target, true)
	req := deliver(history)
	restore = c.reject("audit_logs", "WHEN (NEW.result='SUCCESS')")
	c.call(c.member, req, "DEPENDENCY_UNAVAILABLE")
	restore()
	c.expectCount(1, "SELECT count(*) FROM device_material_deliveries WHERE id=? AND state='ACTIVE'", history.DeliveryId)
	out := c.call(c.member, req, "").(*pb.ReadMaterialPartResponse)
	if out.GetExternalUrl() != "https://manuals.example.org/firmware" {
		t.Fatal("lost original link")
	}
	c.expectCount(0, "SELECT count(*) FROM audit_logs WHERE change_summary::text LIKE '%example.org%'")
	c.expectCount(0, "SELECT count(*) FROM device_operations WHERE input_digest LIKE ?", "%"+history.Ticket+"%")
	versions := c.call(c.member, &pb.ListMaterialVersionsRequest{Source: source, AssetId: id}, "").(*pb.ListMaterialVersionsResponse).List
	if versions.Total != 2 || versions.Items[0].RevisionNo != 2 || versions.Items[1].Current || strings.Contains(versions.String(), "https://") {
		t.Fatal("invalid historical list")
	}
	if c.runtime.Exec("UPDATE device_material_versions SET title='覆盖' WHERE asset_id=?", id).Error == nil {
		t.Fatal("published metadata not immutable")
	}
	if c.runtime.Exec("DELETE FROM device_material_versions WHERE asset_id=?", id).Error == nil {
		t.Fatal("published revision not immutable")
	}
	current := &pb.MaterialTarget{AssetId: id, ExpectedVersion: 2, RevisionId: versions.Items[0].RevisionId}
	next := prepare("再次修改说明", current)
	deletion := c.call(c.member, &pb.PreviewMaterialDeletionRequest{ModelId: model.ModelId, Target: current, Reason: "整份停止使用"}, "").(*pb.PreviewMaterialDeletionResponse).Preview
	c.orderedWrites(c.member, next, c.member, &pb.DeleteModelMaterialRequest{
		OperationId: uuid.NewString(), PreviewToken: deletion.PreviewToken, Summary: deletion.Summary,
	}, "STATE_CONFLICT")
	c.expectCount(1, "SELECT count(*) FROM device_materials WHERE id=? AND deleted_at IS NULL AND version=3", id)
	c.expectCount(3, "SELECT count(*) FROM device_material_versions WHERE asset_id=?", id)
	row := c.call(c.member, &pb.ListManagedMaterialsRequest{ModelId: model.ModelId}, "").(*pb.ListManagedMaterialsResponse).List.Items[0]
	current = &pb.MaterialTarget{AssetId: id, ExpectedVersion: row.Version, RevisionId: row.RevisionId}
	next = prepare("删除前修改", current)
	deletion = c.call(c.member, &pb.PreviewMaterialDeletionRequest{ModelId: model.ModelId, Target: current, Reason: "归档"}, "").(*pb.PreviewMaterialDeletionResponse).Preview
	c.orderedWrites(c.member, &pb.DeleteModelMaterialRequest{
		OperationId: uuid.NewString(), PreviewToken: deletion.PreviewToken, Summary: deletion.Summary,
	}, c.member, next, "TARGET_NOT_FOUND")
	c.expectCount(1, "SELECT count(*) FROM device_materials WHERE id=? AND deleted_at IS NOT NULL AND version=4", id)
	c.expectCount(3, "SELECT count(*) FROM device_material_versions WHERE asset_id=?", id)
	t.Logf("C09 C10 audited changes %s, three immutable revisions, concurrent edit and deletion, failed publication and delivery rolled back", id)
}

func TestDeviceMaterialUploadIsolationAndCleanup(t *testing.T) {
	c, model := materialSetup(t)
	data := []byte("staged")
	digest := fmt.Sprintf("%x", sha256.Sum256(data))
	begin := func(reason string) *pb.MaterialUpload {
		m := c.call(c.member, &pb.BeginMaterialUploadRequest{OperationId: uuid.NewString(), Model: model, FileName: "现场手册.pdf", MediaType: "application/pdf", Size: int64(len(data)), Sha256: digest}, reason)
		if reason != "" {
			return nil
		}
		return m.(*pb.BeginMaterialUploadResponse).Upload
	}
	u := begin("")
	req := &pb.PutMaterialPartRequest{OperationId: uuid.NewString(), UploadId: u.UploadId, Part: 1, Sha256: digest, ContentBase64: base64.StdEncoding.EncodeToString(data)}
	c.call(c.member, req, "")
	req.OperationId = uuid.NewString()
	c.call(c.member, req, "")
	c.expectCount(1, "SELECT count(*) FROM device_material_parts WHERE upload_id=?", u.UploadId)
	c.call(c.member, &pb.GetMaterialUploadRequest{UploadId: u.UploadId}, "")
	c.call(c.second, &pb.GetMaterialUploadRequest{UploadId: u.UploadId}, "FORBIDDEN")
	x, y := begin(""), begin("")
	begin("RATE_LIMITED")
	c.call(c.member, &pb.CancelMaterialUploadRequest{UploadId: x.UploadId, OperationId: uuid.NewString()}, "")
	c.exec("UPDATE device_material_uploads SET expires_at=clock_timestamp()-interval '1 second' WHERE id=?", u.UploadId)
	pool, err := c.runtime.DB()
	check(t, err)
	check(t, c.module.Cleanup(ctx, pool))
	check(t, c.module.Cleanup(ctx, pool))
	c.expectCount(0, "SELECT count(*) FROM device_material_parts WHERE upload_id=?", u.UploadId)
	c.expectCount(1, "SELECT count(*) FROM device_material_uploads WHERE id=? AND state='EXPIRED' AND cleaned_at IS NOT NULL", u.UploadId)
	c.expectCount(1, "SELECT count(*) FROM device_material_uploads WHERE id=? AND state='RECEIVING' AND cleaned_at IS NULL", y.UploadId)
	t.Log("H02 H13 chunk replay, 3-active quota, cancelled and expired staging reclaimed twice")
}
