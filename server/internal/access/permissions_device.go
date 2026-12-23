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

	TypeDomain       = "device.type"
	ModelDomain      = "device.model"
	ModelLibrary     = "device.model.library"
	ModelViaDevice   = "device.model.via_device"
	TypeRead         = "device.type.read"
	TypeCreate       = "device.type.create"
	TypeUpdate       = "device.type.update"
	TypeMove         = "device.type.move"
	TypeEnable       = "device.type.enable"
	TypeDisable      = "device.type.disable"
	TypeDelete       = "device.type.delete"
	TypeSplit        = "device.type.split"
	ModelRead        = "device.model.read"
	ModelCreate      = "device.model.create"
	ModelUpdate      = "device.model.update"
	ModelCorrect     = "device.model.correct"
	ModelEnable      = "device.model.enable"
	ModelDisable     = "device.model.disable"
	ModelDelete      = "device.model.delete"
	ModelClassify    = "device.model.classify"
	ModelHistory     = "device.model.history"
	BindModel        = "device.item.bind_model"
	ReplaceModel     = "device.item.replace_model"
	UnbindModel      = "device.item.unbind_model"
	BatchBindModel   = "device.item.batch_bind_model"
	MaterialPreview  = "device.material.preview"
	MaterialDownload = "device.material.download"
	MaterialHistory  = "device.material.history"
	MaterialManage   = "device.material.manage"
	MaterialDelete   = "device.material.delete"

	AllDevices      = "device.item.all"
	SelectedDevices = "device.item.by_id"
	CreatedDevices  = "device.item.created_by_me"
	DevicesByGroup  = "device.item.by_group"
	TargetGroups    = "device.item.target_groups"
	AllTargetGroups = "device.item.all_target_groups"
	AllGroups       = "device.group.all"
	SelectedGroups  = "device.group.by_id"
)

// Device supplies the full user scope for each action, including future rows.
func Device() Module {
	m := Module{Module: "device", Version: 2, RPCs: map[string]string{}}
	scope := func(code, domain, name, description string, list, all bool) {
		s := ScopeDefinition{Code: code, Module: m.Module, Domain: domain, Name: name, Description: description, Version: 1, Dynamic: true,
			Capabilities: []string{"MATCH", "FILTER", "PREVIEW", "REVISION"}, ParameterType: ParameterType("none"), EditorKey: "identity.none",
			ManagedOnly: code == AllTargetGroups}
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
	scope(AllTargetGroups, DeviceDomain, "全部目标组", "可维护现有和今后创建的分组成员，仍须同时满足设备范围", false, true)
	scope(AllGroups, GroupDomain, "全部分组", "包括今后新建的分组", false, true)
	scope(SelectedGroups, GroupDomain, "指定分组", "仅包括所选分组，删除后同名重建不再命中", true, false)

	scope(ModelLibrary, ModelDomain, "独立型号库", "仅凭本条授权中的型号库查看权访问。历史内容还需同一授权同一来源的历史权和预览或下载权。", false, true)
	scope(ModelViaDevice, ModelDomain, "经可见设备", "须凭本条授权可见且关联该型号的设备。登记、换型或移组会改变资料访问。历史内容还需同一授权同一来源的历史权和预览或下载权。", false, false)

	action := func(code, name, domain string, rpcs ...string) {
		p := Permission{Code: code, Name: name, Description: name, Module: m.Module, Version: 2, SortOrder: int32(len(m.Permissions) + 1),
			SubjectKinds: []string{UserKind}, RiskLevel: RiskHigh, ScopeDomain: domain, ScopeRequired: domain != "", Status: "PERMISSION_STATUS_ACTIVE"}
		switch domain {
		case DeviceDomain:
			p.FullScope = []string{AllDevices}
			p.ScopeRules = []ScopeRule{{Code: AllDevices, Standalone: true}, {Code: SelectedDevices}, {Code: CreatedDevices}, {Code: DevicesByGroup}}
			if code != DeviceRead {
				p.Dependencies = []string{DeviceRead}
			}
		case GroupDomain:
			p.FullScope = []string{AllGroups}
			p.ScopeRules = []ScopeRule{{Code: AllGroups, Standalone: true}, {Code: SelectedGroups}}
			if code != GroupRead {
				p.Dependencies = []string{GroupRead}
			}
		}
		switch code {
		case DeviceRead, GroupRead, DeviceHistory:
			p.RiskLevel = RiskNormal
		case DeviceCreate, DeviceImport:
			p.FullScope = []string{CreatedDevices}
			p.ScopeRules = []ScopeRule{{Code: CreatedDevices, Standalone: true}}
			p.MaxGroups = 1
			p.InspectionMode = "INSPECTION_MODE_CREATE"
			p.ContextFields = []ContextField{{Name: "ungrouped", Label: "登记为未分组设备", ParameterType: ParameterType("boolean"), Required: true}}
		case MembershipManage:
			p.FullScope = []string{AllDevices, AllTargetGroups}
			p.RiskLevel = RiskProtected
			p.ProtectTarget = true
			p.InspectionMode = "INSPECTION_MODE_TRANSFER"
			p.ContextFields = []ContextField{{Name: "target_group", Label: "目标组", Domain: GroupDomain, ParameterType: ParameterType("identifier"), Required: true},
				{Name: "joining", Label: "加入分组（否为移出）", ParameterType: ParameterType("boolean"), Required: true}}
			p.ScopeRules = []ScopeRule{
				{Code: TargetGroups, GroupSlot: "目标组"}, {Code: AllTargetGroups, GroupSlot: "目标组"},
				{Code: AllDevices, GroupSlot: "设备范围"}, {Code: SelectedDevices, GroupSlot: "设备范围"},
				{Code: CreatedDevices, GroupSlot: "设备范围"}, {Code: DevicesByGroup, GroupSlot: "设备范围"},
			}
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
		catalogPolicy(&p)
		p.defaults()
		m.Permissions = append(m.Permissions, p)
		for _, rpc := range rpcs {
			m.RPCs["/device.v1.DeviceService/"+rpc] = code
		}
	}
	action(DeviceRead, "查看设备", DeviceDomain, "ListDevices", "GetDevice", "ListVisibleDeviceGroups", "GetDeviceOperation", "GetLinkedModel", "ListVisibleCatalogFilters", "GetBindingResult")
	action(DeviceCreate, "手动注册", DeviceDomain, "PreviewRegistration", "RegisterDevice", "ListRegistrationOptions")
	action(DeviceUpdate, "编辑设备", DeviceDomain, "PreviewDeviceUpdate", "UpdateDevice", "ListDirectTypeOptions")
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
	action(TypeRead, "查看设备类型", "", "ListDeviceTypes", "GetDeviceType", "ListTypeEvents", "GetTypeOperation")
	action(TypeCreate, "创建类型", "", "CreateDeviceType")
	action(TypeUpdate, "编辑类型", "", "PreviewTypeUpdate", "UpdateDeviceType")
	action(TypeMove, "移动类型", "", "PreviewTypeMove", "MoveDeviceType")
	action(TypeEnable, "启用类型", "", "PreviewTypeEnable", "EnableDeviceType")
	action(TypeDisable, "停用类型", "", "PreviewTypeDisable", "DisableDeviceType")
	action(TypeDelete, "删除类型", "", "PreviewTypeDeletion", "DeleteDeviceType")
	action(TypeSplit, "细分类型", "", "BeginTypeSplit", "PutTypeSplitPart", "PreviewTypeSplit", "SplitDeviceType")
	action(ModelRead, "查看型号库", "", "ListDeviceModels", "GetDeviceModel", "GetModelOperation", "GetMaterialOperation")
	action(ModelCreate, "创建型号", "", "PreviewModelCreation", "CreateDeviceModel")
	action(ModelUpdate, "编辑型号", "", "PreviewModelUpdate", "UpdateDeviceModel")
	action(ModelCorrect, "纠正型号身份", "", "PreviewModelCorrection", "CorrectModelIdentity")
	action(ModelEnable, "启用型号", "", "PreviewModelEnable", "EnableDeviceModels")
	action(ModelDisable, "停用型号", "", "PreviewModelDisable", "DisableDeviceModels")
	action(ModelDelete, "删除型号", "", "PreviewModelDeletion", "DeleteDeviceModel")
	action(ModelClassify, "调整型号分类", "", "PreviewModelClassification", "ClassifyDeviceModels")
	action(ModelHistory, "查看型号变更历史", "", "ListModelEvents")
	action(BindModel, "关联已有设备", DeviceDomain, "ListModelBindingOptions", "PreviewModelBinding", "BindDeviceModel")
	action(ReplaceModel, "更正设备型号", DeviceDomain, "ListModelReplacementOptions", "PreviewModelReplacement", "ReplaceDeviceModel")
	action(UnbindModel, "解除设备型号", DeviceDomain, "PreviewModelDetachment", "UnbindDeviceModel")
	action(BatchBindModel, "批量补关联", DeviceDomain, "ListBatchBindingOptions", "PreviewBatchModelBinding", "BatchBindDeviceModel")
	action(MaterialPreview, "预览技术资料", ModelDomain, "ListPreviewMaterials", "StartMaterialPreview", "ReadMaterialPreview")
	action(MaterialDownload, "下载或打开外链", ModelDomain, "ListDownloadMaterials", "StartMaterialDownload", "ReadMaterialPart")
	action(MaterialHistory, "查看历史版本", ModelDomain, "ListVersionedMaterials", "ListMaterialVersions")
	action(MaterialManage, "维护技术资料", "", "ListManagedMaterials", "BeginMaterialUpload", "PutMaterialPart", "PrepareMaterialUpload", "GetMaterialUpload", "CancelMaterialUpload", "PreviewMaterialChange", "SaveModelMaterial", "SetModelCover")
	action(MaterialDelete, "删除技术资料", "", "ListDeletableMaterials", "PreviewMaterialDeletion", "DeleteModelMaterial")
	return m
}

func catalogPolicy(p *Permission) {
	id := func(name, label, domain string, required bool) ContextField {
		return ContextField{Name: name, Label: label, Domain: domain, ParameterType: ParameterType("identifier"), Required: required}
	}
	switch p.Code {
	case DeviceRead:
		p.Projections = append(p.Projections, MaterialPreview, MaterialDownload, MaterialHistory)
	case DeviceHistory:
		p.Projections = append(p.Projections, TypeRead, ModelHistory)
	case TypeRead, TypeCreate, TypeUpdate, TypeMove, TypeEnable, TypeDisable, TypeDelete, TypeSplit:
		p.GroupName = "设备类型"
		p.Projections = []string{DeviceRead, ModelRead}
		p.Dependencies = []string{TypeRead}
		p.Description = "影响所有关联设备，数量仅显示你有权查看的部分。"
	case ModelRead, ModelCreate, ModelUpdate, ModelCorrect, ModelEnable, ModelDisable, ModelDelete, ModelClassify, ModelHistory:
		p.GroupName = "设备型号"
		p.Projections = []string{DeviceRead}
		p.Dependencies = []string{ModelRead}
		p.Description = "影响所有关联设备，数量仅显示你有权查看的部分。"
	case BindModel, ReplaceModel, BatchBindModel, UnbindModel:
		p.GroupName = "设备关联"
		p.Description = "关联变化会改变经设备可查的资料。操作及读取须在同一授权内匹配这台设备。"
		if p.Code != UnbindModel {
			p.ContextFields = []ContextField{id("model_id", "拟选型号 ID", ModelDomain, true)}
		}
		if p.Code == BatchBindModel {
			p.Dependencies = []string{DeviceRead, BindModel}
		}
	case MaterialPreview, MaterialDownload, MaterialHistory:
		p.GroupName = "技术资料"
		p.Description = "须选一个入口。旧版预览或下载还需本条授权同一入口的历史权。仅有历史权可查版本记录，不能读取旧版文件。"
		p.FullScope = []string{ModelLibrary}
		p.ScopeRules = []ScopeRule{{Code: ModelLibrary, Standalone: true, RequiresSource: true}, {Code: ModelViaDevice, Standalone: true, RequiresSource: true}}
		p.MaxGroups = 1
		p.ConditionalDependencies = []ConditionalDependency{
			{ScopeCode: ModelLibrary, PermissionCode: ModelRead, SameGrant: true},
			{ScopeCode: ModelViaDevice, PermissionCode: DeviceRead, Domain: DeviceDomain, SameGrant: true},
		}
		if p.Code != MaterialHistory {
			p.ConditionalDependencies = append(p.ConditionalDependencies, ConditionalDependency{
				Purpose: "读取旧版", PermissionCode: MaterialHistory, Domain: ModelDomain, SameGrant: true})
		}
		p.ContextFields = []ContextField{
			{Name: "source", Label: "资料入口（L1 为型号库，L2 为经设备）", ParameterType: ParameterType("stringValue"), Required: true},
			id("source_device_id", "来源设备 ID（仅 L2 必填）", DeviceDomain, false),
			id("asset_id", "资料条目 ID", "device.material", true),
			id("revision_id", "修订 ID", "device.revision", true),
			{Name: "history", Label: "读取历史修订", ParameterType: ParameterType("boolean"), Required: true},
		}
	case MaterialManage, MaterialDelete:
		p.Projections = []string{MaterialPreview, MaterialDownload, MaterialHistory}
		p.GroupName = "技术资料"
		p.Dependencies = []string{ModelRead}
		p.Description = "仅管理独立型号库的公共资料，不授予正文、外链和历史内容。"
	}
	switch p.Code {
	case TypeRead:
		p.Dependencies = nil
		p.ReadOnly = true
		p.DisplayActions = []string{TypeCreate, TypeUpdate, TypeMove, TypeEnable, TypeDisable, TypeDelete, TypeSplit}
		p.Description = "查看分类树和历史。型号与实物按各自权限统计。"
	case TypeMove:
		p.TargetDomain = TypeDomain
		p.ContextFields = []ContextField{id("parent_id", "目标父节点 ID（移到根时省略）", TypeDomain, false), {Name: "to_root", Label: "移到根", ParameterType: ParameterType("boolean"), Required: true}}
		p.ConditionalDependencies = []ConditionalDependency{{Purpose: "恢复可用", PermissionCode: TypeEnable, SameGrant: true}}
	case TypeSplit:
		p.Dependencies = []string{TypeCreate, ModelClassify}
	case ModelRead:
		p.Dependencies = nil
		p.ReadOnly = true
		p.DisplayActions = []string{ModelCreate, ModelUpdate, ModelCorrect, ModelEnable, ModelDisable, ModelDelete, ModelClassify, ModelHistory, MaterialManage, MaterialDelete}
		p.Projections = append(p.Projections, MaterialPreview, MaterialDownload, MaterialHistory)
		p.Description = "仅查看型号基本资料。设备数量和技术资料另按各自权限判断。"
	case ModelHistory:
		p.ReadOnly = true
	case ModelCreate, ModelClassify:
		p.Dependencies = []string{TypeRead, ModelRead}
		if p.Code == ModelClassify {
			p.TargetDomain = ModelDomain
			p.ContextFields = []ContextField{id("type_id", "目标末级类型 ID", TypeDomain, true)}
			p.ConditionalDependencies = []ConditionalDependency{{Purpose: "恢复可用", PermissionCode: ModelEnable, SameGrant: true}}
		}
	}
	switch p.Code {
	case TypeRead, ModelRead, ModelHistory, MaterialPreview:
		p.RiskLevel = RiskNormal
	case TypeSplit, ModelCorrect, MaterialDelete:
		p.RiskLevel = RiskProtected
		p.ProtectTarget = true
	}
}
