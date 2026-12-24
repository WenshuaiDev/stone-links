// Package device wires device operations and lifecycle into Stone Links.
package device

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	pb "stone-links/server/gen/device/v1"
	"stone-links/server/internal/app"
	"stone-links/server/internal/modules/device/acquisition"
	"stone-links/server/internal/modules/device/application"
	"stone-links/server/internal/modules/device/catalog"
	"stone-links/server/internal/modules/device/export"
	"stone-links/server/internal/modules/device/material"
	"stone-links/server/internal/modules/device/migrations"
	"stone-links/server/internal/modules/device/scope"
)

const prefix = "/device.v1.DeviceService/"

func auditTarget(m proto.Message) string {
	msg := m.ProtoReflect()
	for _, key := range []protoreflect.Name{"standard_id", "device_id", "group_id", "batch_id", "export_id", "type_id", "model_id", "asset_id", "upload_id"} {
		if f := msg.Descriptor().Fields().ByName(key); f != nil && msg.Has(f) {
			if s := msg.Get(f).String(); len(s) == 36 && uuid.Validate(s) == nil {
				return s
			}
		}
	}
	return ""
}

func Module() app.Module {
	s := new(application.Service)
	acq := new(acquisition.Service)
	jobs := new(export.Service)
	cat := new(catalog.Service)
	files := new(material.Service)
	m := app.Module{
		Manifest:    scope.Extension(),
		Service:     pb.File_device_v1_device_proto.Services().ByName("DeviceService"),
		AuditTarget: auditTarget,
		Lifecycle: app.Lifecycle{
			Migrate: migrations.Migrate, Ready: migrations.Ready,
			Start: func(ctx context.Context, pool *sql.DB, client *redis.Client) error {
				*s = *application.New(client)
				*acq = *acquisition.New(client)
				*cat = *catalog.New(client)
				if err := files.Start(ctx, pool, client); err != nil {
					return err
				}
				if err := application.Cleanup(ctx, pool); err != nil {
					return err
				}
				return jobs.Start(ctx, pool, client)
			}, Cleanup: func(ctx context.Context, pool *sql.DB) error {
				if err := application.Cleanup(ctx, pool); err != nil {
					return err
				}
				return material.Cleanup(ctx, pool)
			}, Close: func() { jobs.Close(); files.Close() },
		},
		Details: map[string]string{
			"CONNECTION_OCCUPIED":              "位置已有接线，请核对后办理更换",
			"INTERVAL_CONFLICT":                "时间与现有记录冲突，请核对有效区间",
			"SEMANTICS_LOCKED":                 "语义已锁定，请另建标准或显式替换",
			"MODE_MISMATCH":                    "模式与现场输出或对端能力不符",
			"ACQUISITION_IN_USE":               "存在需有权人员处理的业务引用",
			"STANDARD_DISABLED":                "标准已停用，不能新增引用",
			"ACQUISITION_LIMIT":                "超出本次变更或设备容量限制",
			"TYPE_NAME_TAKEN":                  "同级已存在该名称",
			"TYPE_IN_USE":                      "类型仍有引用，不能删除",
			"SPLIT_REQUIRED":                   "请通过细分安置现有型号",
			"TYPE_UNAVAILABLE":                 "类型不存在、停用或不可选",
			"MODEL_CODE_TAKEN":                 "型号编码已占用",
			"MODEL_CODE_LOCKED":                "型号已使用，编码不可改",
			"MODEL_IN_USE":                     "型号已有使用记录或被引用",
			"MODEL_INCOMPLETE":                 "启用前请补全型号身份",
			"MODEL_NOT_SELECTABLE":             "型号当前不可选",
			"MODEL_AMBIGUOUS":                  "请用型号编码指定唯一型号",
			"MODEL_MISMATCH":                   "工作表内容与型号资料不符",
			"MODEL_DUPLICATE_CONFIRM_REQUIRED": "请单独确认疑似重复型号",
			"LINK_CHANGED":                     "设备的型号关系已变化",
			"DIFFERENCE_CONFIRM_REQUIRED":      "请确认类型或厂商差异",
			"ASSET_VERSION_CHANGED":            "资料已更新，请重新核对",
			"UPLOAD_INCOMPLETE":                "上传不完整，请核对已收到的分片",
			"CONTENT_REJECTED":                 "文件或链接校验未通过",
			"DELIVERY_EXPIRED":                 "交付已失效，请重新申请",
			"CODE_TAKEN":                       "设备编码已占用", "CODE_LOCKED": "设备编码已锁定", "GROUP_NAME_TAKEN": "组名已使用",
			"DUPLICATE_CONFIRM_REQUIRED": "请确认疑似重复设备", "FILE_CODE_DUPLICATE": "文件内编码重复",
			"INVALID_STATE": "当前状态不允许此操作", "DEVICE_IN_USE": "仍有业务关联", "GROUP_NOT_EMPTY": "组内仍有设备",
			"OPERATION_MISMATCH": "操作编号与原输入不符", "TASK_EXPIRED": "任务已过期", "EXPORT_SCOPE_CHANGED": "导出范围已变化",
		},
		Operations: map[string]app.Operation{}, Handlers: map[string]app.Handler{},
	}
	add := func(name, verb, path string, mode app.Execution, limit int64, h app.Handler) {
		passive := name == "GetExportStatus" || name == "DownloadExportPart" || name == "StartMaterialPreview" || name == "ReadMaterialPreview" || name == "StartMaterialDownload" || name == "ReadMaterialPart" || name == "PutMaterialPart" || name == "PrepareMaterialUpload" || name == "GetMaterialUpload"
		m.Operations[prefix+name] = app.Operation{Passive: passive, Detached: name == "PreviewImport" || name == "GetExportStatus" || name == "DownloadExportPart", Method: verb, Path: "/api/device/v1/" + path, Mode: mode, Limit: limit}
		m.Handlers[prefix+name] = h
	}
	add("ListDevices", "POST", "items/list", app.Read, 256<<10, s.ListDevices)
	add("GetDevice", "GET", "items/detail", app.Read, 16<<10, s.GetDevice)
	add("ListDeviceHistory", "GET", "items/history", app.Read, 16<<10, s.ListDeviceHistory)
	add("PreviewRegistration", "POST", "items/register-preview", app.Read, 16<<10, s.PreviewRegistration)
	add("RegisterDevice", "POST", "items/register", app.Write, 16<<10, s.RegisterDevice)
	add("PreviewDeviceUpdate", "POST", "items/update-preview", app.Read, 16<<10, s.PreviewDeviceUpdate)
	add("UpdateDevice", "POST", "items/update", app.Write, 16<<10, s.UpdateDevice)
	add("PreviewEnable", "POST", "items/enable-preview", app.Read, 256<<10, s.PreviewEnable)
	add("EnableDevices", "POST", "items/enable", app.Segmented, 16<<10, s.EnableDevices)
	add("PreviewDisable", "POST", "items/disable-preview", app.Read, 256<<10, s.PreviewDisable)
	add("DisableDevices", "POST", "items/disable", app.Segmented, 16<<10, s.DisableDevices)
	add("PreviewRetire", "POST", "items/retire-preview", app.Read, 256<<10, s.PreviewRetire)
	add("RetireDevices", "POST", "items/retire", app.Segmented, 16<<10, s.RetireDevices)
	add("PreviewDelete", "POST", "items/delete-preview", app.Read, 256<<10, s.PreviewDelete)
	add("DeleteDevices", "POST", "items/delete", app.Segmented, 16<<10, s.DeleteDevices)
	add("ListDeviceGroups", "GET", "groups/list", app.Read, 16<<10, s.ListDeviceGroups)
	add("GetDeviceGroup", "GET", "groups/detail", app.Read, 16<<10, s.GetDeviceGroup)
	add("CreateDeviceGroup", "POST", "groups/create", app.Write, 16<<10, s.CreateDeviceGroup)
	add("UpdateDeviceGroup", "POST", "groups/update", app.Write, 16<<10, s.UpdateDeviceGroup)
	add("PreviewGroupDeletion", "POST", "groups/delete-preview", app.Read, 16<<10, s.PreviewGroupDeletion)
	add("DeleteDeviceGroup", "POST", "groups/delete", app.Write, 16<<10, s.DeleteDeviceGroup)
	add("ListMembershipOptions", "GET", "members/options", app.Read, 16<<10, s.ListMembershipOptions)
	add("PreviewMembership", "POST", "members/preview", app.Read, 256<<10, s.PreviewMembership)
	add("ChangeMembership", "POST", "members/apply", app.Segmented, 16<<10, s.ChangeMembership)
	add("ListVisibleDeviceGroups", "GET", "items/group-filters", app.Read, 16<<10, s.ListVisibleDeviceGroups)
	add("GetImportTemplate", "GET", "import/template", app.Read, 16<<10, s.GetImportTemplate)
	add("PreviewImport", "POST", "import/preview", app.Read, 3<<20, s.PreviewImport)
	add("ListImportRows", "GET", "import/rows", app.Read, 16<<10, s.ListImportRows)
	add("ImportDevices", "POST", "import/confirm", app.Segmented, 256<<10, s.ImportDevices)
	add("GetImportResult", "GET", "import/result", app.Read, 16<<10, s.GetImportResult)
	add("GetImportFailures", "GET", "import/failures", app.Read, 16<<10, s.GetImportFailures)
	add("PreviewExport", "POST", "export/preview", app.Read, 256<<10, jobs.PreviewExport)
	add("StartExport", "POST", "export/start", app.Task, 256<<10, jobs.StartExport)
	add("GetExportStatus", "GET", "export/status", app.Read, 16<<10, jobs.GetExportStatus)
	add("DownloadExportPart", "GET", "export/part", app.Read, 16<<10, jobs.DownloadExportPart)
	add("CancelExport", "POST", "export/cancel", app.Task, 16<<10, jobs.CancelExport)
	add("GetMembershipResult", "GET", "members/result", app.Read, 16<<10, s.GetMembershipResult)
	add("GetDeviceOperation", "GET", "items/operation", app.Read, 16<<10, s.GetDeviceOperation)
	add("GetGroupOperation", "GET", "groups/operation", app.Read, 16<<10, s.GetGroupOperation)
	add("GetGroupCreation", "GET", "groups/creation", app.Read, 16<<10, s.GetGroupCreation)
	add("ListDeviceTypes", "POST", "types/list", app.Read, 16<<10, cat.ListDeviceTypes)
	add("GetDeviceType", "GET", "types/detail", app.Read, 16<<10, cat.GetDeviceType)
	add("ListTypeEvents", "GET", "types/history", app.Read, 16<<10, cat.ListTypeEvents)
	add("CreateDeviceType", "POST", "types/create", app.Write, 16<<10, cat.CreateDeviceType)
	add("PreviewTypeUpdate", "POST", "types/update-preview", app.Read, 16<<10, cat.PreviewTypeUpdate)
	add("UpdateDeviceType", "POST", "types/update", app.Write, 16<<10, cat.UpdateDeviceType)
	add("PreviewTypeMove", "POST", "types/move-preview", app.Read, 16<<10, cat.PreviewTypeMove)
	add("MoveDeviceType", "POST", "types/move", app.Write, 16<<10, cat.MoveDeviceType)
	add("PreviewTypeEnable", "POST", "types/enable-preview", app.Read, 16<<10, cat.PreviewTypeEnable)
	add("EnableDeviceType", "POST", "types/enable", app.Write, 16<<10, cat.EnableDeviceType)
	add("PreviewTypeDisable", "POST", "types/disable-preview", app.Read, 16<<10, cat.PreviewTypeDisable)
	add("DisableDeviceType", "POST", "types/disable", app.Write, 16<<10, cat.DisableDeviceType)
	add("PreviewTypeDeletion", "POST", "types/delete-preview", app.Read, 16<<10, cat.PreviewTypeDeletion)
	add("DeleteDeviceType", "POST", "types/delete", app.Write, 16<<10, cat.DeleteDeviceType)
	add("BeginTypeSplit", "POST", "types/split-begin", app.Write, 256<<10, cat.BeginTypeSplit)
	add("PutTypeSplitPart", "POST", "types/split-part", app.Write, 256<<10, cat.PutTypeSplitPart)
	add("PreviewTypeSplit", "POST", "types/split-preview", app.Read, 16<<10, cat.PreviewTypeSplit)
	add("SplitDeviceType", "POST", "types/split", app.Write, 16<<10, cat.SplitDeviceType)
	add("GetTypeOperation", "GET", "types/operation", app.Read, 16<<10, cat.GetTypeOperation)
	add("ListDeviceModels", "POST", "models/list", app.Read, 16<<10, cat.ListDeviceModels)
	add("GetDeviceModel", "GET", "models/detail", app.Read, 16<<10, cat.GetDeviceModel)
	add("PreviewModelCreation", "POST", "models/create-preview", app.Read, 256<<10, cat.PreviewModelCreation)
	add("CreateDeviceModel", "POST", "models/create", app.Write, 16<<10, cat.CreateDeviceModel)
	add("PreviewModelUpdate", "POST", "models/update-preview", app.Read, 256<<10, cat.PreviewModelUpdate)
	add("UpdateDeviceModel", "POST", "models/update", app.Write, 16<<10, cat.UpdateDeviceModel)
	add("PreviewModelCorrection", "POST", "models/correct-preview", app.Read, 16<<10, cat.PreviewModelCorrection)
	add("CorrectModelIdentity", "POST", "models/correct", app.Write, 16<<10, cat.CorrectModelIdentity)
	add("PreviewModelEnable", "POST", "models/enable-preview", app.Read, 256<<10, cat.PreviewModelEnable)
	add("EnableDeviceModels", "POST", "models/enable", app.Segmented, 16<<10, cat.EnableDeviceModels)
	add("PreviewModelDisable", "POST", "models/disable-preview", app.Read, 256<<10, cat.PreviewModelDisable)
	add("DisableDeviceModels", "POST", "models/disable", app.Segmented, 16<<10, cat.DisableDeviceModels)
	add("PreviewModelDeletion", "POST", "models/delete-preview", app.Read, 16<<10, cat.PreviewModelDeletion)
	add("DeleteDeviceModel", "POST", "models/delete", app.Write, 16<<10, cat.DeleteDeviceModel)
	add("PreviewModelClassification", "POST", "models/classify-preview", app.Read, 256<<10, cat.PreviewModelClassification)
	add("ClassifyDeviceModels", "POST", "models/classify", app.Segmented, 16<<10, cat.ClassifyDeviceModels)
	add("ListModelEvents", "GET", "models/history", app.Read, 16<<10, cat.ListModelEvents)
	add("GetModelOperation", "GET", "models/operation", app.Read, 16<<10, cat.GetModelOperation)
	add("GetLinkedModel", "GET", "items/linked-model", app.Read, 16<<10, s.GetLinkedModel)
	add("ListVisibleCatalogFilters", "POST", "items/catalog-filters", app.Read, 16<<10, s.ListVisibleCatalogFilters)
	add("ListRegistrationOptions", "POST", "choices/create", app.Read, 16<<10, s.ListRegistrationOptions)
	add("ListDirectTypeOptions", "POST", "choices/edit", app.Read, 16<<10, s.ListDirectTypeOptions)
	add("ListModelBindingOptions", "POST", "choices/bind", app.Read, 16<<10, s.ListModelBindingOptions)
	add("ListModelReplacementOptions", "POST", "choices/replace", app.Read, 16<<10, s.ListModelReplacementOptions)
	add("ListBatchBindingOptions", "POST", "choices/batch", app.Read, 256<<10, s.ListBatchBindingOptions)
	add("PreviewModelBinding", "POST", "links/bind-preview", app.Read, 16<<10, s.PreviewModelBinding)
	add("BindDeviceModel", "POST", "links/bind", app.Write, 16<<10, s.BindDeviceModel)
	add("PreviewModelReplacement", "POST", "links/replace-preview", app.Read, 16<<10, s.PreviewModelReplacement)
	add("ReplaceDeviceModel", "POST", "links/replace", app.Write, 16<<10, s.ReplaceDeviceModel)
	add("PreviewModelDetachment", "POST", "links/unbind-preview", app.Read, 16<<10, s.PreviewModelDetachment)
	add("UnbindDeviceModel", "POST", "links/unbind", app.Write, 16<<10, s.UnbindDeviceModel)
	add("PreviewBatchModelBinding", "POST", "links/batch-preview", app.Read, 256<<10, s.PreviewBatchModelBinding)
	add("BatchBindDeviceModel", "POST", "links/batch", app.Segmented, 256<<10, s.BatchBindDeviceModel)
	add("GetBindingResult", "GET", "links/result", app.Read, 16<<10, s.GetBindingResult)
	add("ListPreviewMaterials", "POST", "materials/preview-list", app.Read, 16<<10, files.ListPreviewMaterials)
	add("ListDownloadMaterials", "POST", "materials/download-list", app.Read, 16<<10, files.ListDownloadMaterials)
	add("ListVersionedMaterials", "POST", "materials/history-list", app.Read, 16<<10, files.ListVersionedMaterials)
	add("ListMaterialVersions", "POST", "materials/versions", app.Read, 16<<10, files.ListMaterialVersions)
	add("StartMaterialPreview", "POST", "materials/preview-start", app.Write, 16<<10, files.StartMaterialPreview)
	add("ReadMaterialPreview", "POST", "materials/preview-part", app.Write, 16<<10, files.ReadMaterialPreview)
	add("StartMaterialDownload", "POST", "materials/download-start", app.Write, 16<<10, files.StartMaterialDownload)
	add("ReadMaterialPart", "POST", "materials/download-part", app.Write, 16<<10, files.ReadMaterialPart)
	add("ListManagedMaterials", "POST", "materials/manage-list", app.Read, 16<<10, files.ListManagedMaterials)
	add("BeginMaterialUpload", "POST", "materials/upload-begin", app.Write, 16<<10, files.BeginMaterialUpload)
	add("PutMaterialPart", "POST", "materials/upload-part", app.Write, 256<<10, files.PutMaterialPart)
	add("PrepareMaterialUpload", "POST", "materials/upload-prepare", app.Task, 16<<10, files.PrepareMaterialUpload)
	add("GetMaterialUpload", "GET", "materials/upload-status", app.Read, 16<<10, files.GetMaterialUpload)
	add("CancelMaterialUpload", "POST", "materials/upload-cancel", app.Write, 16<<10, files.CancelMaterialUpload)
	add("PreviewMaterialChange", "POST", "materials/save-preview", app.Read, 256<<10, files.PreviewMaterialChange)
	add("SaveModelMaterial", "POST", "materials/save", app.Write, 16<<10, files.SaveModelMaterial)
	add("SetModelCover", "POST", "materials/cover", app.Write, 16<<10, files.SetModelCover)
	add("ListDeletableMaterials", "POST", "materials/delete-list", app.Read, 16<<10, files.ListDeletableMaterials)
	add("PreviewMaterialDeletion", "POST", "materials/delete-preview", app.Read, 16<<10, files.PreviewMaterialDeletion)
	add("DeleteModelMaterial", "POST", "materials/delete", app.Write, 16<<10, files.DeleteModelMaterial)
	add("GetMaterialOperation", "GET", "materials/operation", app.Read, 16<<10, files.GetMaterialOperation)
	add("ListMetricStandards", "POST", "standards/list", app.Read, 16<<10, acq.Handle)
	add("GetMetricStandard", "GET", "standards/detail", app.Read, 16<<10, acq.Handle)
	add("ListStandardEvents", "POST", "standards/history", app.Read, 16<<10, acq.Handle)
	add("ListStandardReferences", "POST", "standards/references", app.Read, 16<<10, acq.Handle)
	add("PreviewStandardChange", "POST", "standards/change-preview", app.Read, 16<<10, acq.Handle)
	add("SaveMetricStandard", "POST", "standards/change", app.Write, 16<<10, acq.Handle)
	add("PreviewStandardDeletion", "POST", "standards/delete-preview", app.Read, 16<<10, acq.Handle)
	add("DeleteMetricStandard", "POST", "standards/delete", app.Write, 16<<10, acq.Handle)
	add("GetStandardOperation", "GET", "standards/operation", app.Read, 16<<10, acq.Handle)
	add("GetModelCapability", "GET", "capabilities/detail", app.Read, 16<<10, acq.Handle)
	add("ListCapabilityStandards", "POST", "capabilities/choices", app.Read, 16<<10, acq.Handle)
	add("PreviewCapabilityChange", "POST", "capabilities/change-preview", app.Read, 256<<10, acq.Handle)
	add("SaveModelCapability", "POST", "capabilities/change", app.Write, 16<<10, acq.Handle)
	add("GetCapabilityOperation", "GET", "capabilities/operation", app.Read, 16<<10, acq.Handle)
	add("GetAcquisitionSummary", "GET", "acquisition/summary", app.Read, 16<<10, acq.Handle)
	add("ListAcquisitionChannels", "POST", "acquisition/channels", app.Read, 16<<10, acq.Handle)
	add("ListDeviceMetrics", "POST", "acquisition/metrics", app.Read, 16<<10, acq.Handle)
	add("GetAcquisitionCapability", "GET", "acquisition/capability", app.Read, 16<<10, acq.Handle)
	add("ListMetricChoices", "POST", "acquisition/choices", app.Read, 16<<10, acq.Handle)
	add("PreviewChannelChange", "POST", "acquisition/channel-preview", app.Read, 256<<10, acq.Handle)
	add("SaveChannelChange", "POST", "acquisition/channel", app.Write, 16<<10, acq.Handle)
	add("PreviewMetricChange", "POST", "acquisition/metric-preview", app.Read, 256<<10, acq.Handle)
	add("SaveMetricChange", "POST", "acquisition/metric", app.Write, 16<<10, acq.Handle)
	add("PreviewChannelGeneration", "POST", "acquisition/generate-preview", app.Read, 256<<10, acq.Handle)
	add("GenerateChannels", "POST", "acquisition/generate", app.Write, 16<<10, acq.Handle)
	add("ListDeviceConnections", "POST", "connections/list", app.Read, 16<<10, acq.Handle)
	add("ListConnectionChoices", "POST", "connections/choices", app.Read, 16<<10, acq.Handle)
	add("PreviewConnectionChange", "POST", "connections/change-preview", app.Read, 256<<10, acq.Handle)
	add("SaveConnectionChange", "POST", "connections/change", app.Write, 16<<10, acq.Handle)
	add("ListAcquisitionHistory", "POST", "acquisition/history", app.Read, 16<<10, acq.Handle)
	add("CheckAcquisition", "POST", "acquisition/check", app.Read, 16<<10, acq.Handle)
	add("ResolveCurrentMetric", "POST", "acquisition/resolve", app.Read, 16<<10, acq.Handle)
	add("ResolveHistoricalMetric", "POST", "acquisition/resolve-at", app.Read, 16<<10, acq.Handle)
	add("GetAcquisitionOperation", "GET", "acquisition/operation", app.Read, 16<<10, acq.Handle)
	return m
}
