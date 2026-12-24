package device

import (
	"fmt"
	"google.golang.org/protobuf/reflect/protoreflect"
	"testing"

	"stone-links/server/internal/access"
	"stone-links/server/internal/app"
)

// These cases come from §8, independently of the executable's manifest.
// Adding a new method to the descriptor alone must fail this test.
func TestDeviceRPCs(t *testing.T) {
	m := Module()
	validate := func(m app.Module) error { return (app.Assembly{Modules: []app.Module{m}}).ValidateRoutes() }
	if err := validate(m); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Freeze([]access.Module{m.Manifest.Definition}); err != nil {
		t.Fatal(err)
	}
	if len(m.Handlers) != 148 || len(m.Manifest.Definition.Permissions) != 51 || len(m.Manifest.Definition.Scopes) != 10 {
		t.Fatal("incomplete catalog")
	}
	cases := []struct {
		name, verb, path, action string
		mode                     app.Execution
		kib                      int64
	}{
		{"ListDevices", "POST", "/api/device/v1/items/list", "device.item.read", app.Read, 256},
		{"GetDevice", "GET", "/api/device/v1/items/detail", "device.item.read", app.Read, 16},
		{"ListDeviceHistory", "GET", "/api/device/v1/items/history", "device.item.history", app.Read, 16},
		{"PreviewRegistration", "POST", "/api/device/v1/items/register-preview", "device.item.create", app.Read, 16},
		{"RegisterDevice", "POST", "/api/device/v1/items/register", "device.item.create", app.Write, 16},
		{"PreviewDeviceUpdate", "POST", "/api/device/v1/items/update-preview", "device.item.update", app.Read, 16},
		{"UpdateDevice", "POST", "/api/device/v1/items/update", "device.item.update", app.Write, 16},
		{"PreviewEnable", "POST", "/api/device/v1/items/enable-preview", "device.item.enable", app.Read, 256},
		{"EnableDevices", "POST", "/api/device/v1/items/enable", "device.item.enable", app.Segmented, 16},
		{"PreviewDisable", "POST", "/api/device/v1/items/disable-preview", "device.item.disable", app.Read, 256},
		{"DisableDevices", "POST", "/api/device/v1/items/disable", "device.item.disable", app.Segmented, 16},
		{"PreviewRetire", "POST", "/api/device/v1/items/retire-preview", "device.item.retire", app.Read, 256},
		{"RetireDevices", "POST", "/api/device/v1/items/retire", "device.item.retire", app.Segmented, 16},
		{"PreviewDelete", "POST", "/api/device/v1/items/delete-preview", "device.item.delete", app.Read, 256},
		{"DeleteDevices", "POST", "/api/device/v1/items/delete", "device.item.delete", app.Segmented, 16},
		{"ListDeviceGroups", "GET", "/api/device/v1/groups/list", "device.group.read", app.Read, 16},
		{"GetDeviceGroup", "GET", "/api/device/v1/groups/detail", "device.group.read", app.Read, 16},
		{"CreateDeviceGroup", "POST", "/api/device/v1/groups/create", "device.group.create", app.Write, 16},
		{"UpdateDeviceGroup", "POST", "/api/device/v1/groups/update", "device.group.update", app.Write, 16},
		{"PreviewGroupDeletion", "POST", "/api/device/v1/groups/delete-preview", "device.group.delete", app.Read, 16},
		{"DeleteDeviceGroup", "POST", "/api/device/v1/groups/delete", "device.group.delete", app.Write, 16},
		{"ListMembershipOptions", "GET", "/api/device/v1/members/options", "device.membership.manage", app.Read, 16},
		{"PreviewMembership", "POST", "/api/device/v1/members/preview", "device.membership.manage", app.Read, 256},
		{"ChangeMembership", "POST", "/api/device/v1/members/apply", "device.membership.manage", app.Segmented, 16},
		{"ListVisibleDeviceGroups", "GET", "/api/device/v1/items/group-filters", "device.item.read", app.Read, 16},
		{"GetImportTemplate", "GET", "/api/device/v1/import/template", "device.item.import", app.Read, 16},
		{"PreviewImport", "POST", "/api/device/v1/import/preview", "device.item.import", app.Read, 3072},
		{"ListImportRows", "GET", "/api/device/v1/import/rows", "device.item.import", app.Read, 16},
		{"ImportDevices", "POST", "/api/device/v1/import/confirm", "device.item.import", app.Segmented, 256},
		{"GetImportResult", "GET", "/api/device/v1/import/result", "device.item.import", app.Read, 16},
		{"GetImportFailures", "GET", "/api/device/v1/import/failures", "device.item.import", app.Read, 16},
		{"PreviewExport", "POST", "/api/device/v1/export/preview", "device.item.export", app.Read, 256},
		{"StartExport", "POST", "/api/device/v1/export/start", "device.item.export", app.Task, 256},
		{"GetExportStatus", "GET", "/api/device/v1/export/status", "device.item.export", app.Read, 16},
		{"DownloadExportPart", "GET", "/api/device/v1/export/part", "device.item.export", app.Read, 16},
		{"CancelExport", "POST", "/api/device/v1/export/cancel", "device.item.export", app.Task, 16},
		{"GetMembershipResult", "GET", "/api/device/v1/members/result", "device.membership.manage", app.Read, 16},
		{"GetDeviceOperation", "GET", "/api/device/v1/items/operation", "device.item.read", app.Read, 16},
		{"GetGroupOperation", "GET", "/api/device/v1/groups/operation", "device.group.read", app.Read, 16},
		{"GetGroupCreation", "GET", "/api/device/v1/groups/creation", "device.group.create", app.Read, 16},
		{"ListDeviceTypes", "POST", "/api/device/v1/types/list", "device.type.read", app.Read, 16},
		{"GetDeviceType", "GET", "/api/device/v1/types/detail", "device.type.read", app.Read, 16},
		{"ListTypeEvents", "GET", "/api/device/v1/types/history", "device.type.read", app.Read, 16},
		{"CreateDeviceType", "POST", "/api/device/v1/types/create", "device.type.create", app.Write, 16},
		{"PreviewTypeUpdate", "POST", "/api/device/v1/types/update-preview", "device.type.update", app.Read, 16},
		{"UpdateDeviceType", "POST", "/api/device/v1/types/update", "device.type.update", app.Write, 16},
		{"PreviewTypeMove", "POST", "/api/device/v1/types/move-preview", "device.type.move", app.Read, 16},
		{"MoveDeviceType", "POST", "/api/device/v1/types/move", "device.type.move", app.Write, 16},
		{"PreviewTypeEnable", "POST", "/api/device/v1/types/enable-preview", "device.type.enable", app.Read, 16},
		{"EnableDeviceType", "POST", "/api/device/v1/types/enable", "device.type.enable", app.Write, 16},
		{"PreviewTypeDisable", "POST", "/api/device/v1/types/disable-preview", "device.type.disable", app.Read, 16},
		{"DisableDeviceType", "POST", "/api/device/v1/types/disable", "device.type.disable", app.Write, 16},
		{"PreviewTypeDeletion", "POST", "/api/device/v1/types/delete-preview", "device.type.delete", app.Read, 16},
		{"DeleteDeviceType", "POST", "/api/device/v1/types/delete", "device.type.delete", app.Write, 16},
		{"BeginTypeSplit", "POST", "/api/device/v1/types/split-begin", "device.type.split", app.Write, 256},
		{"PutTypeSplitPart", "POST", "/api/device/v1/types/split-part", "device.type.split", app.Write, 256},
		{"PreviewTypeSplit", "POST", "/api/device/v1/types/split-preview", "device.type.split", app.Read, 16},
		{"SplitDeviceType", "POST", "/api/device/v1/types/split", "device.type.split", app.Write, 16},
		{"GetTypeOperation", "GET", "/api/device/v1/types/operation", "device.type.read", app.Read, 16},
		{"ListDeviceModels", "POST", "/api/device/v1/models/list", "device.model.read", app.Read, 16},
		{"GetDeviceModel", "GET", "/api/device/v1/models/detail", "device.model.read", app.Read, 16},
		{"PreviewModelCreation", "POST", "/api/device/v1/models/create-preview", "device.model.create", app.Read, 256},
		{"CreateDeviceModel", "POST", "/api/device/v1/models/create", "device.model.create", app.Write, 16},
		{"PreviewModelUpdate", "POST", "/api/device/v1/models/update-preview", "device.model.update", app.Read, 256},
		{"UpdateDeviceModel", "POST", "/api/device/v1/models/update", "device.model.update", app.Write, 16},
		{"PreviewModelCorrection", "POST", "/api/device/v1/models/correct-preview", "device.model.correct", app.Read, 16},
		{"CorrectModelIdentity", "POST", "/api/device/v1/models/correct", "device.model.correct", app.Write, 16},
		{"PreviewModelEnable", "POST", "/api/device/v1/models/enable-preview", "device.model.enable", app.Read, 256},
		{"EnableDeviceModels", "POST", "/api/device/v1/models/enable", "device.model.enable", app.Segmented, 16},
		{"PreviewModelDisable", "POST", "/api/device/v1/models/disable-preview", "device.model.disable", app.Read, 256},
		{"DisableDeviceModels", "POST", "/api/device/v1/models/disable", "device.model.disable", app.Segmented, 16},
		{"PreviewModelDeletion", "POST", "/api/device/v1/models/delete-preview", "device.model.delete", app.Read, 16},
		{"DeleteDeviceModel", "POST", "/api/device/v1/models/delete", "device.model.delete", app.Write, 16},
		{"PreviewModelClassification", "POST", "/api/device/v1/models/classify-preview", "device.model.classify", app.Read, 256},
		{"ClassifyDeviceModels", "POST", "/api/device/v1/models/classify", "device.model.classify", app.Segmented, 16},
		{"ListModelEvents", "GET", "/api/device/v1/models/history", "device.model.history", app.Read, 16},
		{"GetModelOperation", "GET", "/api/device/v1/models/operation", "device.model.read", app.Read, 16},
		{"GetLinkedModel", "GET", "/api/device/v1/items/linked-model", "device.item.read", app.Read, 16},
		{"ListVisibleCatalogFilters", "POST", "/api/device/v1/items/catalog-filters", "device.item.read", app.Read, 16},
		{"ListRegistrationOptions", "POST", "/api/device/v1/choices/create", "device.item.create", app.Read, 16},
		{"ListDirectTypeOptions", "POST", "/api/device/v1/choices/edit", "device.item.update", app.Read, 16},
		{"ListModelBindingOptions", "POST", "/api/device/v1/choices/bind", "device.item.bind_model", app.Read, 16},
		{"ListModelReplacementOptions", "POST", "/api/device/v1/choices/replace", "device.item.replace_model", app.Read, 16},
		{"ListBatchBindingOptions", "POST", "/api/device/v1/choices/batch", "device.item.batch_bind_model", app.Read, 256},
		{"PreviewModelBinding", "POST", "/api/device/v1/links/bind-preview", "device.item.bind_model", app.Read, 16},
		{"BindDeviceModel", "POST", "/api/device/v1/links/bind", "device.item.bind_model", app.Write, 16},
		{"PreviewModelReplacement", "POST", "/api/device/v1/links/replace-preview", "device.item.replace_model", app.Read, 16},
		{"ReplaceDeviceModel", "POST", "/api/device/v1/links/replace", "device.item.replace_model", app.Write, 16},
		{"PreviewModelDetachment", "POST", "/api/device/v1/links/unbind-preview", "device.item.unbind_model", app.Read, 16},
		{"UnbindDeviceModel", "POST", "/api/device/v1/links/unbind", "device.item.unbind_model", app.Write, 16},
		{"PreviewBatchModelBinding", "POST", "/api/device/v1/links/batch-preview", "device.item.batch_bind_model", app.Read, 256},
		{"BatchBindDeviceModel", "POST", "/api/device/v1/links/batch", "device.item.batch_bind_model", app.Segmented, 256},
		{"GetBindingResult", "GET", "/api/device/v1/links/result", "device.item.read", app.Read, 16},
		{"ListPreviewMaterials", "POST", "/api/device/v1/materials/preview-list", "device.material.preview", app.Read, 16},
		{"ListDownloadMaterials", "POST", "/api/device/v1/materials/download-list", "device.material.download", app.Read, 16},
		{"ListVersionedMaterials", "POST", "/api/device/v1/materials/history-list", "device.material.history", app.Read, 16},
		{"ListMaterialVersions", "POST", "/api/device/v1/materials/versions", "device.material.history", app.Read, 16},
		{"StartMaterialPreview", "POST", "/api/device/v1/materials/preview-start", "device.material.preview", app.Write, 16},
		{"ReadMaterialPreview", "POST", "/api/device/v1/materials/preview-part", "device.material.preview", app.Write, 16},
		{"StartMaterialDownload", "POST", "/api/device/v1/materials/download-start", "device.material.download", app.Write, 16},
		{"ReadMaterialPart", "POST", "/api/device/v1/materials/download-part", "device.material.download", app.Write, 16},
		{"ListManagedMaterials", "POST", "/api/device/v1/materials/manage-list", "device.material.manage", app.Read, 16},
		{"BeginMaterialUpload", "POST", "/api/device/v1/materials/upload-begin", "device.material.manage", app.Write, 16},
		{"PutMaterialPart", "POST", "/api/device/v1/materials/upload-part", "device.material.manage", app.Write, 256},
		{"PrepareMaterialUpload", "POST", "/api/device/v1/materials/upload-prepare", "device.material.manage", app.Task, 16},
		{"GetMaterialUpload", "GET", "/api/device/v1/materials/upload-status", "device.material.manage", app.Read, 16},
		{"CancelMaterialUpload", "POST", "/api/device/v1/materials/upload-cancel", "device.material.manage", app.Write, 16},
		{"PreviewMaterialChange", "POST", "/api/device/v1/materials/save-preview", "device.material.manage", app.Read, 256},
		{"SaveModelMaterial", "POST", "/api/device/v1/materials/save", "device.material.manage", app.Write, 16},
		{"SetModelCover", "POST", "/api/device/v1/materials/cover", "device.material.manage", app.Write, 16},
		{"ListDeletableMaterials", "POST", "/api/device/v1/materials/delete-list", "device.material.delete", app.Read, 16},
		{"PreviewMaterialDeletion", "POST", "/api/device/v1/materials/delete-preview", "device.material.delete", app.Read, 16},
		{"DeleteModelMaterial", "POST", "/api/device/v1/materials/delete", "device.material.delete", app.Write, 16},
		{"GetMaterialOperation", "GET", "/api/device/v1/materials/operation", "device.model.read", app.Read, 16},
		{"ListMetricStandards", "POST", "/api/device/v1/standards/list", "device.standard.read", app.Read, 16},
		{"GetMetricStandard", "GET", "/api/device/v1/standards/detail", "device.standard.read", app.Read, 16},
		{"ListStandardEvents", "POST", "/api/device/v1/standards/history", "device.standard.read", app.Read, 16},
		{"ListStandardReferences", "POST", "/api/device/v1/standards/references", "device.standard.read", app.Read, 16},
		{"PreviewStandardChange", "POST", "/api/device/v1/standards/change-preview", "device.standard.manage", app.Read, 16},
		{"SaveMetricStandard", "POST", "/api/device/v1/standards/change", "device.standard.manage", app.Write, 16},
		{"PreviewStandardDeletion", "POST", "/api/device/v1/standards/delete-preview", "device.standard.delete", app.Read, 16},
		{"DeleteMetricStandard", "POST", "/api/device/v1/standards/delete", "device.standard.delete", app.Write, 16},
		{"GetStandardOperation", "GET", "/api/device/v1/standards/operation", "device.standard.read", app.Read, 16},
		{"GetModelCapability", "GET", "/api/device/v1/capabilities/detail", "device.model.read", app.Read, 16},
		{"ListCapabilityStandards", "POST", "/api/device/v1/capabilities/choices", "device.model.manage_capability", app.Read, 16},
		{"PreviewCapabilityChange", "POST", "/api/device/v1/capabilities/change-preview", "device.model.manage_capability", app.Read, 256},
		{"SaveModelCapability", "POST", "/api/device/v1/capabilities/change", "device.model.manage_capability", app.Write, 16},
		{"GetCapabilityOperation", "GET", "/api/device/v1/capabilities/operation", "device.model.read", app.Read, 16},
		{"GetAcquisitionSummary", "GET", "/api/device/v1/acquisition/summary", "device.item.read_acquisition", app.Read, 16},
		{"ListAcquisitionChannels", "POST", "/api/device/v1/acquisition/channels", "device.item.read_acquisition", app.Read, 16},
		{"ListDeviceMetrics", "POST", "/api/device/v1/acquisition/metrics", "device.item.read_acquisition", app.Read, 16},
		{"GetAcquisitionCapability", "GET", "/api/device/v1/acquisition/capability", "device.item.read_acquisition", app.Read, 16},
		{"ListMetricChoices", "POST", "/api/device/v1/acquisition/choices", "device.item.manage_metric", app.Read, 16},
		{"PreviewChannelChange", "POST", "/api/device/v1/acquisition/channel-preview", "device.item.manage_channel", app.Read, 256},
		{"SaveChannelChange", "POST", "/api/device/v1/acquisition/channel", "device.item.manage_channel", app.Write, 16},
		{"PreviewMetricChange", "POST", "/api/device/v1/acquisition/metric-preview", "device.item.manage_metric", app.Read, 256},
		{"SaveMetricChange", "POST", "/api/device/v1/acquisition/metric", "device.item.manage_metric", app.Write, 16},
		{"PreviewChannelGeneration", "POST", "/api/device/v1/acquisition/generate-preview", "device.item.manage_channel", app.Read, 256},
		{"GenerateChannels", "POST", "/api/device/v1/acquisition/generate", "device.item.manage_channel", app.Write, 16},
		{"ListDeviceConnections", "POST", "/api/device/v1/connections/list", "device.item.read_connection", app.Read, 16},
		{"ListConnectionChoices", "POST", "/api/device/v1/connections/choices", "device.item.manage_connection", app.Read, 16},
		{"PreviewConnectionChange", "POST", "/api/device/v1/connections/change-preview", "device.item.manage_connection", app.Read, 256},
		{"SaveConnectionChange", "POST", "/api/device/v1/connections/change", "device.item.manage_connection", app.Write, 16},
		{"ListAcquisitionHistory", "POST", "/api/device/v1/acquisition/history", "device.item.acquisition_history", app.Read, 16},
		{"CheckAcquisition", "POST", "/api/device/v1/acquisition/check", "device.item.read_acquisition", app.Read, 16},
		{"ResolveCurrentMetric", "POST", "/api/device/v1/acquisition/resolve", "device.item.read_acquisition", app.Read, 16},
		{"ResolveHistoricalMetric", "POST", "/api/device/v1/acquisition/resolve-at", "device.item.acquisition_history", app.Read, 16},
		{"GetAcquisitionOperation", "GET", "/api/device/v1/acquisition/operation", "device.item.read_acquisition", app.Read, 16},
	}
	for i, c := range cases {
		id := fmt.Sprintf("D%02d", i+1)
		if i >= 114 {
			id = fmt.Sprintf("X%02d", i-113)
		} else if i >= 40 {
			id = fmt.Sprintf("N%02d", i-39)
		}
		t.Run(id+"_"+c.name, func(t *testing.T) {
			rpc := prefix + c.name
			method := m.Service.Methods().ByName(protoreflect.Name(c.name))
			policy := app.Operation{Passive: i == 33 || i == 34 || i >= 97 && i <= 100 || i >= 103 && i <= 105, Detached: i == 26 || i == 33 || i == 34, Method: c.verb, Path: c.path, Limit: c.kib << 10, Mode: c.mode}
			if method == nil || string(method.Input().FullName()) != "device.v1."+c.name+"Request" || string(method.Output().FullName()) != "device.v1."+c.name+"Response" ||
				m.Handlers[rpc] == nil || m.Manifest.Definition.RPCs[rpc] != c.action || m.Operations[rpc] != policy {
				t.Fatal("descriptor or execution policy mismatch")
			}
			for _, remove := range []func(app.Module){
				func(x app.Module) { delete(x.Handlers, rpc) },
				func(x app.Module) { delete(x.Operations, rpc) },
				func(x app.Module) { delete(x.Manifest.Definition.RPCs, rpc) },
				func(x app.Module) { p := policy; p.Path += "/bad"; x.Operations[rpc] = p },
			} {
				x := Module()
				remove(x)
				if validate(x) == nil {
					t.Fatal("incomplete mapping accepted")
				}
			}
		})
	}
}
func TestDeviceRejectsInvalidDependencies(t *testing.T) {
	for _, dep := range []string{access.DeviceUpdate, access.GroupRead, "device.item.unknown", "identity.user.read"} {
		def := access.Device()
		for i := range def.Permissions {
			if def.Permissions[i].Code == access.DeviceRead {
				def.Permissions[i].Dependencies = []string{dep}
			}
		}
		if _, err := access.Freeze([]access.Module{def}); err == nil {
			t.Errorf("invalid dependency accepted %s", dep)
		}
	}
}
