package catalog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

var modelCode = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")

func multiline(xs []string, max int) ([]string, bool) {
	for _, s := range xs {
		if _, ok := d.Text(s, false, max); !ok {
			return nil, false
		}
	}
	text := strings.TrimSpace(strings.Join(xs, "\n"))
	return lines(text), utf8.RuneCountInString(text) <= max
}
func normalizeModel(x *pb.ModelInput, allowAuto bool) error {
	var ok bool
	if x.Name, ok = d.Text(x.Name, true, 100); !ok {
		return invalid("name")
	}
	code := strings.TrimSpace(x.GetCode())
	if code == "" && !allowAuto || code != "" && !modelCode.MatchString(code) {
		return invalid("code")
	}
	x.Code = opt(strings.ToUpper(code))
	for _, f := range []struct {
		value **string
		limit int
		field string
	}{
		{&x.Manufacturer, 128, "manufacturer"}, {&x.VendorModel, 100, "vendorModel"}, {&x.HardwareVersion, 64, "hardwareVersion"},
	} {
		if *f.value == nil {
			continue
		}
		v, ok := d.Text(**f.value, false, f.limit)
		if !ok {
			return invalid(f.field)
		}
		*f.value = opt(v)
	}
	if x.DescriptionLines, ok = multiline(x.DescriptionLines, 2000); !ok {
		return invalid("descriptionLines")
	}
	if x.SpecificationLines, ok = multiline(x.SpecificationLines, 4000); !ok {
		return invalid("specificationLines")
	}
	return nil
}
func asInput(x *pb.DeviceModel) *pb.ModelInput {
	if x == nil {
		return &pb.ModelInput{}
	}
	return &pb.ModelInput{Code: opt(x.Code), Name: x.Name, Manufacturer: opt(x.Manufacturer), VendorModel: opt(x.VendorModel), HardwareVersion: opt(x.HardwareVersion), DescriptionLines: x.DescriptionLines, SpecificationLines: x.SpecificationLines}
}
func diffModel(old, x *pb.ModelInput) []*pb.Difference {
	changes := change(nil, "code", old.GetCode(), x.GetCode())
	changes = change(changes, "name", old.Name, x.Name)
	changes = change(changes, "manufacturer", old.GetManufacturer(), x.GetManufacturer())
	changes = change(changes, "vendorModel", old.GetVendorModel(), x.GetVendorModel())
	changes = change(changes, "hardwareVersion", old.GetHardwareVersion(), x.GetHardwareVersion())
	changes = change(changes, "description", strings.Join(old.DescriptionLines, "\n"), strings.Join(x.DescriptionLines, "\n"))
	return change(changes, "specification", strings.Join(old.SpecificationLines, "\n"), strings.Join(x.SpecificationLines, "\n"))
}

type modelChange struct {
	old                   *pb.DeviceModel
	input                 *pb.ModelInput
	action, reason, proof string
	preview               *pb.CatalogPreview
}

func (t transaction) checkModelCode(code, exclude string) error {
	if code == "" {
		return nil
	}
	var taken bool
	err := t.row("SELECT EXISTS(SELECT FROM device_models WHERE code=$1 AND id IS DISTINCT FROM $2::uuid AND deleted_at IS NULL)", code, opt(exclude)).Scan(&taken)
	if err != nil {
		return err
	}
	if taken {
		return conflict("MODEL_CODE_TAKEN", "code")
	}
	return nil
}

// Recompute effective manufacturers using the proposed value for all affected
// live relations at once. A match can itself be one of those relations.
// Only the opaque proof retains hidden IDs. The preview shows authorized labels.
func (t transaction) deviceConflicts(id, maker string, preview *pb.CatalogPreview) (string, error) {
	pred, args, err := t.devices(3)
	if err != nil {
		return "", err
	}
	rows, err := t.rows(`WITH affected AS MATERIALIZED (
   SELECT id,serial_key FROM devices WHERE model_id=$1 AND status<>'RETIRED' AND deleted_at IS NULL
 ), candidates AS (
   SELECT d.id,d.serial_key FROM devices d WHERE d.deleted_at IS NULL AND d.model_id IS NULL AND d.status<>'RETIRED'
   AND d.manufacturer_key=upper($2 COLLATE "C")
   UNION ALL
   SELECT d.id,d.serial_key FROM devices d WHERE d.deleted_at IS NULL AND d.status='RETIRED'
   AND d.manufacturer_key=upper($2 COLLATE "C")
   UNION ALL
   SELECT d.id,d.serial_key FROM devices d JOIN device_models m ON m.id=d.model_id
   WHERE d.deleted_at IS NULL AND d.status<>'RETIRED' AND m.deleted_at IS NULL
    AND (m.id=$1 OR m.manufacturer_key=upper($2 COLLATE "C"))
 ), matches AS (
   SELECT c.id FROM candidates c WHERE $2<>'' AND c.serial_key IS NOT NULL AND EXISTS
       (SELECT FROM affected x WHERE x.serial_key=c.serial_key AND x.id<>c.id)
 ), involved AS (
   SELECT id,true AS matched FROM matches UNION ALL SELECT id,false FROM affected
 )
 SELECT d.id,d.serial_number,d.version,d.membership_version,i.matched,(`+pred+`),d.device_code,d.name
 FROM (SELECT id,bool_or(matched) AS matched FROM involved GROUP BY id) i JOIN devices d ON d.id=i.id ORDER BY d.id`,
		append([]any{id, maker}, args...)...)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var facts []any
	for rows.Next() {
		var dev pb.DeviceLabel
		var serial *string
		var match, visible bool
		if err = rows.Scan(&dev.DeviceId, &serial, &dev.Version, &dev.MembershipVersion, &match, &visible, &dev.DeviceCode, &dev.Name); err != nil {
			return "", err
		}
		facts = append(facts, []any{dev.DeviceId, serial, dev.Version, dev.MembershipVersion, match, visible})
		if match {
			preview.DuplicateDevice = true
			if visible && len(preview.MatchingDevices) < 20 {
				preview.MatchingDevices = append(preview.MatchingDevices, &dev)
			}
		}
	}
	return digest(facts, sources(t.plan.Related[a.DeviceRead])), rows.Err()
}
func (t transaction) modelCount(modelID string) (*int64, error) {
	if !t.has(a.DeviceRead) {
		return nil, nil
	}
	pred, args, err := t.devices(2)
	if err != nil {
		return nil, err
	}
	var count int64
	err = t.row("SELECT count(*) FROM devices d WHERE model_id=$1 AND deleted_at IS NULL AND status<>'RETIRED' AND "+pred, append([]any{modelID}, args...)...).Scan(&count)
	return &count, err
}
func (t transaction) prepareModel(input proto.Message) (*modelChange, error) {
	c := &modelChange{preview: &pb.CatalogPreview{}}
	preview := c.preview
	var err error
	if r, ok := input.(interface{ GetTarget() *pb.ModelTarget }); ok {
		c.old, err = t.modelTarget(r.GetTarget())
		if err != nil {
			return nil, err
		}
		preview.AffectedDevices, err = t.modelCount(c.old.ModelId)
		if err != nil {
			return nil, err
		}
		preview.Warnings = append(preview.Warnings, "影响所有关联设备，数量仅显示你有权查看的部分。退役设备保留当时的标签。")
	}
	old := asInput(c.old)
	x := asInput(c.old)
	switch r := input.(type) {
	case *pb.PreviewModelCreationRequest:
		if r.Input == nil {
			return nil, invalid("input")
		}
		x = proto.Clone(r.Input).(*pb.ModelInput)
		category, err := t.typeTarget(x.Type)
		if err != nil {
			return nil, err
		}
		if !category.Available || !category.Leaf {
			return nil, conflict("TYPE_UNAVAILABLE", "type")
		}
		c.action = "CREATE"
		preview.Summary = "新建待启用型号"
		preview.Changes = change(nil, "path", "", path(category.PathNames))
	case *pb.PreviewModelUpdateRequest:
		if err = checkMask(r.ChangedFields, []bool{r.Code != nil, r.Name != nil}, len(r.DescriptionLines) > 0, len(r.SpecificationLines) > 0); err != nil {
			return nil, err
		}
		if r.Code != nil {
			if c.old.CodeLocked {
				return nil, conflict("MODEL_CODE_LOCKED", "code")
			}
			x.Code = r.Code
		}
		if r.Name != nil {
			x.Name = *r.Name
		}
		if slices.Contains(r.ChangedFields, pb.ModelField_MODEL_FIELD_DESCRIPTION) {
			x.DescriptionLines = r.DescriptionLines
		}
		if slices.Contains(r.ChangedFields, pb.ModelField_MODEL_FIELD_SPECIFICATION) {
			x.SpecificationLines = r.SpecificationLines
		}
		c.action = "UPDATE"
		preview.Summary = "编辑型号基本资料"
		if c.old.CodeLocked {
			preview.Warnings = append(preview.Warnings, "已首次使用，型号编码已锁定。")
		}
	case *pb.PreviewModelCorrectionRequest:
		if !required(r.Reason, 256) {
			return nil, invalid("reason")
		}
		if err = checkMask(r.ChangedFields, []bool{r.Manufacturer != nil, r.VendorModel != nil, r.HardwareVersion != nil}); err != nil {
			return nil, err
		}
		if r.Manufacturer != nil {
			x.Manufacturer = r.Manufacturer
		}
		if r.VendorModel != nil {
			x.VendorModel = r.VendorModel
		}
		if r.HardwareVersion != nil {
			x.HardwareVersion = r.HardwareVersion
		}
		c.reason = strings.TrimSpace(r.Reason)
		c.action = "CORRECT"
		preview.Summary = "纠正型号身份"
		preview.Warnings = append(preview.Warnings, "请复核型号能力与现场配置的差异。现有通道、指标和接线保持不变。")
	case *pb.PreviewModelDeletionRequest:
		if !required(r.Reason, 256) {
			return nil, invalid("reason")
		}
		var used bool
		err = t.row(`SELECT EXISTS(SELECT FROM devices WHERE model_id=$1 AND deleted_at IS NULL)
   OR EXISTS(SELECT FROM device_materials WHERE model_id=$1 AND deleted_at IS NULL)
   OR EXISTS(SELECT FROM device_capabilities WHERE model_id=$1 AND is_current AND NOT cleared)
   OR EXISTS(SELECT FROM device_model_references WHERE model_id=$1)`, c.old.ModelId).Scan(&used)
		if err != nil {
			return nil, err
		}
		if c.old.CodeLocked || used {
			return nil, conflict("MODEL_IN_USE", "target")
		}
		c.reason = strings.TrimSpace(r.Reason)
		c.action = "DELETE"
		preview.Summary = "删除型号并释放编码"
		preview.Changes = change(nil, "code", c.old.Code, "")
		c.proof = digest(c.old.CatalogStamp, preview.Changes)
		c.input = x
		return c, nil
	default:
		return nil, invalid("target")
	}
	if err = normalizeModel(x, c.old == nil); err != nil {
		return nil, err
	}
	if c.old != nil && c.old.Status != pb.ModelStatus_MODEL_STATUS_PENDING && (x.Manufacturer == nil || x.VendorModel == nil) {
		return nil, conflict("MODEL_INCOMPLETE", "manufacturer")
	}
	if err = t.checkModelCode(x.GetCode(), c.old.GetModelId()); err != nil {
		return nil, err
	}
	preview.Changes = append(preview.Changes, diffModel(old, x)...)
	if len(preview.Changes) == 0 {
		return nil, invalid("changedFields")
	}
	if c.old == nil {
		preview.ModelInput = x
		if x.Code == nil {
			preview.Warnings = append(preview.Warnings, "提交时自动分配型号编码。")
		}
	}
	var matches []string
	var deviceProof string
	if c.action == "CREATE" || c.action == "CORRECT" {
		if x.Manufacturer != nil && x.VendorModel != nil {
			q := filter{}
			q.add("m.manufacturer_key=upper(" + q.bind(*x.Manufacturer) + " COLLATE \"C\")")
			q.add("m.vendor_model_key=upper(" + q.bind(*x.VendorModel) + " COLLATE \"C\")")
			if c.old != nil {
				q.add("m.id<>" + q.bind(c.old.ModelId))
			}
			preview.MatchingModels, err = t.models(q, "")
			if err != nil {
				return nil, err
			}
			for _, m := range preview.MatchingModels {
				matches = append(matches, m.CatalogStamp)
			}
			preview.DuplicateModel = len(matches) > 0
			if preview.DuplicateModel {
				preview.Warnings = append(preview.Warnings, "厂商与厂商型号相同，请核对已有型号。")
			}
		}
		if c.old != nil && x.GetManufacturer() != c.old.Manufacturer {
			deviceProof, err = t.deviceConflicts(c.old.ModelId, x.GetManufacturer(), preview)
			if err != nil {
				return nil, err
			}
			if preview.DuplicateDevice {
				preview.Warnings = append(preview.Warnings, "更正后存在厂商与出厂序列号相同的设备，可能包含不可见设备。")
			}
		}
	}
	c.input = x
	c.proof = digest(c.old.GetCatalogStamp(), c.old.GetCodeLocked(), preview.Changes, preview.AffectedDevices, matches, deviceProof)
	return c, nil
}

func (s *Service) previewModel(t transaction, r proto.Message) (*pb.CatalogPreview, error) {
	c, err := t.prepareModel(r)
	if err != nil {
		return nil, err
	}
	c.preview.PreviewToken, c.preview.ExpiresAt, err = s.save(t, r, c.proof, nil)
	return c.preview, err
}
func (t transaction) nextCode() (string, error) {
	for {
		var next int64
		if err := t.row("SELECT nextval('device_model_code_seq')").Scan(&next); err != nil {
			return "", err
		}
		code := fmt.Sprintf("MDL-%08d", next)
		err := t.checkModelCode(code, "")
		if err == nil {
			return code, nil
		}
		var issue *in.Error
		if !errors.As(err, &issue) || issue.DetailCode != "MODEL_CODE_TAKEN" {
			return "", err
		}
	}
}
func (s *Service) commitModel(t transaction, r confirmation, input proto.Message, modelOK, deviceOK bool) (*pb.Receipt, *pb.DeviceModel, error) {
	op, replay, err := t.begin(r, r.GetPreviewToken(), "")
	if err != nil {
		return nil, nil, err
	}
	if replay {
		return receipt(op), nil, nil
	}
	f, err := s.load(t, r.GetPreviewToken(), input)
	if err != nil {
		return nil, nil, err
	}
	if err = t.Lock("catalog"); err != nil {
		return nil, nil, err
	}
	if target, ok := input.(interface{ GetTarget() *pb.ModelTarget }); ok {
		if err = t.exec("SELECT id FROM device_models WHERE id=$1 FOR UPDATE", target.GetTarget().GetModelId()); err != nil {
			return nil, nil, err
		}
	}
	c, err := t.prepareModel(input)
	if err != nil {
		return nil, nil, err
	}
	if f.Proof != c.proof {
		return nil, nil, stale()
	}
	if c.preview.DuplicateModel && !modelOK {
		return nil, nil, conflict("MODEL_DUPLICATE_CONFIRM_REQUIRED", "confirmModelDuplicate")
	}
	if c.preview.DuplicateDevice && !deviceOK {
		return nil, nil, conflict("DUPLICATE_CONFIRM_REQUIRED", "confirmDeviceDuplicate")
	}
	if c.preview.DuplicateModel != modelOK || c.preview.DuplicateDevice != deviceOK {
		return nil, nil, invalid("confirmation")
	}
	x := c.input
	id := c.old.GetModelId()
	version := c.old.GetVersion() + 1
	switch c.action {
	case "CREATE":
		id = uuid.NewString()
		if x.Code == nil {
			code, err := t.nextCode()
			if err != nil {
				return nil, nil, err
			}
			x.Code = &code
			c.preview.Changes = change(c.preview.Changes, "code", "", code)
		}
		err = t.exec(`INSERT INTO device_models(id,type_id,code,name,manufacturer,vendor_model,hardware_version,description,specification,created_by,updated_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$10)`, id, x.Type.TypeId, x.GetCode(), x.Name, x.Manufacturer, x.VendorModel, x.HardwareVersion,
			opt(strings.Join(x.DescriptionLines, "\n")), opt(strings.Join(x.SpecificationLines, "\n")), t.actor())
	case "UPDATE":
		err = t.exec(`UPDATE device_models SET code=$2,name=$3,description=$4,specification=$5,updated_by=$6,updated_at=clock_timestamp(),
  version=version+1 WHERE id=$1`, id, x.GetCode(), x.Name, opt(strings.Join(x.DescriptionLines, "\n")), opt(strings.Join(x.SpecificationLines, "\n")), t.actor())
	case "CORRECT":
		err = t.exec(`UPDATE device_models SET manufacturer=$2,vendor_model=$3,hardware_version=$4,updated_by=$5,
   updated_at=clock_timestamp(),version=version+1 WHERE id=$1`, id, x.Manufacturer, x.VendorModel, x.HardwareVersion, t.actor())
	case "DELETE":
		err = t.exec(`UPDATE device_models SET deleted_at=clock_timestamp(),deleted_by=$2,updated_by=$2,updated_at=clock_timestamp(),
  version=version+1 WHERE id=$1 AND NOT EXISTS(SELECT FROM device_capabilities WHERE model_id=$1 AND is_current AND NOT cleared)`, id, t.actor())
	}
	if err != nil {
		return nil, nil, err
	}
	_, err = t.record(op, event{modelID: id, action: c.action, reason: c.reason, version: version, changes: c.preview.Changes})
	if err != nil {
		return nil, nil, err
	}
	rec, err := t.finish(op, id, a.ModelDomain, fields(c.preview.Changes, c.action), version)
	if err != nil || c.action == "DELETE" {
		return rec, nil, err
	}
	current, err := t.readModel(id)
	return rec, current, err
}
