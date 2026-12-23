package access

const (
	DeviceDomain = "device.item"
	GroupDomain  = "device.group"

	DeviceRead       = "device.item.read"
	DeviceCreate     = "device.item.create"
	DeviceUpdate     = "device.item.update"
	DeviceEnable     = "device.item.enable"
	DeviceDisable    = "device.item.disable"
	DeviceRetire     = "device.item.retire"
	DeviceDelete     = "device.item.delete"
	DeviceHistory    = "device.item.history"
	DeviceImport     = "device.item.import"
	DeviceExport     = "device.item.export"
	GroupRead        = "device.group.read"
	GroupCreate      = "device.group.create"
	GroupUpdate      = "device.group.update"
	GroupDelete      = "device.group.delete"
	MembershipManage = "device.membership.manage"

	AllDevices      = "device.item.all"
	SelectedDevices = "device.item.by_id"
	CreatedDevices  = "device.item.created_by_me"
	DevicesByGroup  = "device.item.by_group"
	TargetGroups    = "device.item.target_groups"
	AllGroups       = "device.group.all"
	SelectedGroups  = "device.group.by_id"
)

// Device declares the complete catalog for the optional device assembly.
// No startup template or built-in role references these permissions.
func Device() Module {
	m := Module{Module: "device", Version: 1, RPCs: map[string]string{}}
	scope := func(code, domain, name, description string, list, all bool) {
		s := ScopeDefinition{Code: code, Module: m.Module, Domain: domain, Name: name, Description: description, Version: 1, Dynamic: true,
			Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION"}, ParameterType: ParameterType("none"), EditorKey: "identity.none"}
		if list {
			s.ParameterType = ParameterType("identifierList")
			s.EditorKey = "identity.identifier_list"
			s.Constraints = Constraints{MinimumCount: 1, MaximumCount: 100, Searchable: true}
		}
		if all {
			s.Capabilities = append(s.Capabilities, "ALL")
		}
		m.Scopes = append(m.Scopes, s)
	}
	scope(AllDevices, DeviceDomain, "全部设备", "含今后新增的设备及退役设备，仍受管理状态限制", false, true)
	scope(SelectedDevices, DeviceDomain, "指定设备", "仅包括所选实物，编码变更后仍按原设备识别", true, false)
	scope(CreatedDevices, DeviceDomain, "本人创建", "登记到本人名下，包括本人成功导入的设备", false, false)
	scope(DevicesByGroup, DeviceDomain, "按设备分组", "包含今后入组设备，移出后按最新归属判断", true, false)
	scope(TargetGroups, DeviceDomain, "目标组", "仅限定本次可以维护的组，不授予浏览组内设备的权限", true, false)
	scope(AllGroups, GroupDomain, "全部分组", "包括今后新建的分组", false, true)
	scope(SelectedGroups, GroupDomain, "指定分组", "仅包括所选分组，删除后同名重建不再命中", true, false)

	action := func(code, name, domain string, rpcs ...string) {
		p := Permission{Code: code, Name: name, Description: name, Module: m.Module, Version: 1, SortOrder: int32(len(m.Permissions) + 1),
			SubjectKinds: []string{UserKind}, RiskLevel: RiskHigh, ScopeDomain: domain, ScopeRequired: domain != "", Status: "PERMISSION_STATUS_ACTIVE"}
		switch domain {
		case DeviceDomain:
			p.ScopeRules = []ScopeRule{{Code: AllDevices, Standalone: true}, {Code: SelectedDevices}, {Code: CreatedDevices}, {Code: DevicesByGroup}}
			if code != DeviceRead {
				p.Dependencies = []string{DeviceRead}
			}
		case GroupDomain:
			p.ScopeRules = []ScopeRule{{Code: AllGroups, Standalone: true}, {Code: SelectedGroups}}
			if code != GroupRead {
				p.Dependencies = []string{GroupRead}
			}
		}
		switch code {
		case DeviceRead, GroupRead, DeviceHistory:
			p.RiskLevel = RiskNormal
		case DeviceCreate, DeviceImport:
			p.ScopeRules = []ScopeRule{{Code: CreatedDevices, Standalone: true}}
			p.MaxGroups = 1
			p.InspectionMode = "INSPECTION_MODE_CREATE"
			p.ContextFields = []ContextField{{Name: "ungrouped", Label: "登记为未分组设备", ParameterType: ParameterType("boolean"), Required: true}}
		case MembershipManage:
			p.RiskLevel = RiskProtected
			p.ProtectTarget = true
			p.InspectionMode = "INSPECTION_MODE_TRANSFER"
			p.ContextFields = []ContextField{{Name: "target_group", Label: "目标组", Domain: GroupDomain, ParameterType: ParameterType("identifier"), Required: true},
				{Name: "joining", Label: "加入分组（否为移出）", ParameterType: ParameterType("boolean"), Required: true}}
			p.ScopeRules = []ScopeRule{{Code: TargetGroups, GroupSlot: "目标组"}, {Code: AllDevices, GroupSlot: "设备范围"}, {Code: SelectedDevices, GroupSlot: "设备范围"}, {Code: CreatedDevices, GroupSlot: "设备范围"}, {Code: DevicesByGroup, GroupSlot: "设备范围"}}
		}
		switch domain {
		case DeviceDomain:
			p.Projections = []string{GroupRead}
		case GroupDomain:
			p.Projections = []string{DeviceRead}
		}
		switch code {
		case MembershipManage:
			p.ReferenceScopes = []string{DevicesByGroup}
		case GroupDelete:
			p.ReferenceScopes = []string{DevicesByGroup, TargetGroups, SelectedGroups}
		}
		p.defaults()
		m.Permissions = append(m.Permissions, p)
		for _, rpc := range rpcs {
			m.RPCs["/device.v1.DeviceService/"+rpc] = code
		}
	}
	action(DeviceRead, "查看设备", DeviceDomain, "ListDevices", "GetDevice", "ListVisibleDeviceGroups", "GetDeviceOperation")
	action(DeviceCreate, "手动注册", DeviceDomain, "PreviewRegistration", "RegisterDevice")
	action(DeviceUpdate, "编辑设备", DeviceDomain, "PreviewDeviceUpdate", "UpdateDevice")
	action(DeviceEnable, "启用设备", DeviceDomain, "PreviewEnable", "EnableDevices")
	action(DeviceDisable, "停用设备", DeviceDomain, "PreviewDisable", "DisableDevices")
	action(DeviceRetire, "退役设备", DeviceDomain, "PreviewRetire", "RetireDevices")
	action(DeviceDelete, "删除设备", DeviceDomain, "PreviewDelete", "DeleteDevices")
	action(DeviceHistory, "查看设备历史", DeviceDomain, "ListDeviceHistory")
	action(DeviceImport, "Excel 导入", DeviceDomain, "GetImportTemplate", "PreviewImport", "ListImportRows", "ImportDevices", "GetImportResult", "GetImportFailures")
	action(DeviceExport, "Excel 导出", DeviceDomain, "PreviewExport", "StartExport", "GetExportStatus", "DownloadExportPart", "CancelExport")
	action(GroupRead, "查看分组", GroupDomain, "ListDeviceGroups", "GetDeviceGroup", "GetGroupOperation")
	action(GroupCreate, "创建分组", "", "CreateDeviceGroup", "GetGroupCreation")
	action(GroupUpdate, "编辑分组", GroupDomain, "UpdateDeviceGroup")
	action(GroupDelete, "删除分组", GroupDomain, "PreviewGroupDeletion", "DeleteDeviceGroup")
	action(MembershipManage, "维护分组成员", DeviceDomain, "ListMembershipOptions", "PreviewMembership", "ChangeMembership", "GetMembershipResult")
	return m
}
