// Package device is the composition root for the optional device service.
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
	"stone-links/server/internal/modules/device/application"
	"stone-links/server/internal/modules/device/export"
	"stone-links/server/internal/modules/device/migrations"
	"stone-links/server/internal/modules/device/scope"
)

const prefix = "/device.v1.DeviceService/"

func auditTarget(m proto.Message) string {
	msg := m.ProtoReflect()
	for _, key := range []protoreflect.Name{"device_id", "group_id", "batch_id", "export_id"} {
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
	jobs := new(export.Service)
	m := app.Module{
		Manifest:    scope.Extension(),
		Service:     pb.File_device_v1_device_proto.Services().ByName("DeviceService"),
		AuditTarget: auditTarget,
		Lifecycle: app.Lifecycle{
			Migrate: migrations.Migrate, Ready: migrations.Ready,
			Start: func(ctx context.Context, pool *sql.DB, client *redis.Client) error {
				*s = *application.New(client)
				if err := application.Cleanup(ctx, pool); err != nil {
					return err
				}
				return jobs.Start(ctx, pool, client)
			}, Cleanup: application.Cleanup, Close: jobs.Close,
		},
		Details: map[string]string{
			"CODE_TAKEN": "设备编码已占用", "CODE_LOCKED": "设备编码已锁定", "GROUP_NAME_TAKEN": "组名已使用",
			"DUPLICATE_CONFIRM_REQUIRED": "请确认疑似重复设备", "FILE_CODE_DUPLICATE": "文件内编码重复",
			"INVALID_STATE": "当前状态不允许此操作", "DEVICE_IN_USE": "仍有业务关联", "GROUP_NOT_EMPTY": "组内仍有设备",
			"OPERATION_MISMATCH": "操作编号与原输入不符", "TASK_EXPIRED": "任务已过期", "EXPORT_SCOPE_CHANGED": "导出范围已变化",
		},
		Operations: map[string]app.Operation{}, Handlers: map[string]app.Handler{},
	}
	add := func(name, verb, path string, mode app.Execution, limit int64, h app.Handler) {
		m.Operations[prefix+name] = app.Operation{Detached: name == "PreviewImport" || name == "GetExportStatus" || name == "DownloadExportPart", Method: verb, Path: "/api/device/v1/" + path, Mode: mode, Limit: limit}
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
	return m
}
