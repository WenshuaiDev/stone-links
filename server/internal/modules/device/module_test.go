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
	if len(m.Handlers) != 40 || len(m.Manifest.Definition.Permissions) != 15 || len(m.Manifest.Definition.Scopes) != 7 {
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
	}
	for i, c := range cases {
		t.Run(fmt.Sprintf("D%02d_%s", i+1, c.name), func(t *testing.T) {
			rpc := prefix + c.name
			method := m.Service.Methods().ByName(protoreflect.Name(c.name))
			policy := app.Operation{Detached: i == 26 || i == 33 || i == 34, Method: c.verb, Path: c.path, Limit: c.kib << 10, Mode: c.mode}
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
