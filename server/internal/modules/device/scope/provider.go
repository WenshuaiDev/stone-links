package scope

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/google/uuid"
	a "stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

type reader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func uuidOK(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && parsed.String() == id
}

type provider struct{}

func Extension() in.Extension {
	return in.Extension{Definition: a.Device(), Provider: provider{}, UUIDIdentifiers: true, SessionRevision: true}
}

func (provider) Revision(ctx context.Context, v in.View, _ in.Subject) (string, error) {
	db, ok := v.Native().(reader)
	if !ok {
		return "", unavailable()
	}
	var rev string
	if err := db.QueryRowContext(ctx, "SELECT revision FROM device_scope_state WHERE id=1 AND revision>0").Scan(&rev); err != nil {
		return "", unavailable()
	}
	return rev, nil
}
func optionTable(code string) (string, string, error) {
	switch code {
	case a.SelectedDevices:
		return "devices", "device_code||' · '||name", nil
	case a.DevicesByGroup, a.SelectedGroups, a.TargetGroups:
		return "device_groups", "name", nil
	}
	return "", "", invalid("scopeCode")
}

func (provider) Options(ctx context.Context, v in.View, _ in.Subject, _ string, s a.ScopeDefinition, keyword string, page, pageSize int32) ([]a.Option, int64, error) {
	table, label, e := optionTable(s.Code)
	if e != nil {
		return nil, 0, e
	}
	db, ok := v.Native().(reader)
	if !ok {
		return nil, 0, unavailable()
	}
	where := " FROM " + table + " WHERE deleted_at IS NULL AND strpos(lower(" + label + "),lower($1))>0"
	if uuidOK(keyword) {
		where = " FROM " + table + " WHERE deleted_at IS NULL AND id=$1::uuid"
	}
	var total int64
	if err := db.QueryRowContext(ctx, "SELECT count(*)"+where, keyword).Scan(&total); err != nil {
		return nil, 0, unavailable()
	}
	rows, err := db.QueryContext(ctx, "SELECT id,"+label+where+" ORDER BY 2,1 LIMIT $2 OFFSET $3", keyword, pageSize, (page-1)*pageSize)
	if err != nil {
		return nil, 0, unavailable()
	}
	defer rows.Close()
	var result []a.Option
	for rows.Next() {
		var op a.Option
		if err = rows.Scan(&op.Value, &op.Label); err != nil {
			return nil, 0, unavailable()
		}
		result = append(result, op)
	}
	if rows.Err() != nil {
		return nil, 0, unavailable()
	}
	return result, total, nil
}

func (provider) Validate(ctx context.Context, v in.View, _, _ in.Subject, c in.Condition) (in.Condition, error) {
	switch c.ScopeCode {
	case a.AllDevices, a.AllGroups, a.CreatedDevices, a.AllTargetGroups, a.ModelLibrary, a.ModelViaDevice:
		if c.Parameters.None == nil {
			return c, invalid("parameters")
		}
		return c, nil
	}
	table, _, err := optionTable(c.ScopeCode)
	if err != nil {
		return c, err
	}
	list := c.Parameters.IdentifierList
	if list == nil || len(list.Values) < 1 || len(list.Values) > 100 {
		return c, invalid("parameters.identifierList")
	}
	for _, id := range list.Values {
		if !uuidOK(id) {
			return c, invalid("parameters.identifierList.values")
		}
	}
	db, ok := v.Native().(reader)
	if !ok {
		return c, unavailable()
	}
	rows, err := db.QueryContext(ctx, "SELECT id FROM "+table+" WHERE deleted_at IS NULL AND id=ANY($1::uuid[]) ORDER BY id", list.Values)
	if err != nil {
		return c, unavailable()
	}
	defer rows.Close()
	var keep []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			return c, unavailable()
		}
		keep = append(keep, id)
	}
	if rows.Err() != nil {
		return c, unavailable()
	}
	if len(keep) == 0 {
		return c, &in.Error{Reason: "SCOPE_STALE", Field: "parameters.identifierList.values"}
	}
	c.Parameters.IdentifierList = &in.Values{Values: keep}
	return c, nil
}

// Describe runs after intent and scope validation in the grant editor.
// An identifier list is rehydrated in one query, never by display text.
func (provider) Describe(ctx context.Context, v in.View, c in.Condition) (string, error) {
	var description string
	for _, s := range a.Device().Scopes {
		if s.Code == c.ScopeCode {
			description = s.Name + " · " + s.Description
			break
		}
	}
	if description == "" {
		return "", invalid("scopeCode")
	}
	if c.Parameters.IdentifierList == nil {
		return description, nil
	}
	table, label, err := optionTable(c.ScopeCode)
	db, ok := v.Native().(reader)
	if err != nil || !ok {
		return "", unavailable()
	}
	ids := c.Parameters.IdentifierList.Values
	rows, err := db.QueryContext(ctx, "SELECT "+label+" FROM "+table+" WHERE deleted_at IS NULL AND id=ANY($1::uuid[]) ORDER BY 1,id", ids)
	if err != nil {
		return "", unavailable()
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil {
			return "", unavailable()
		}
		names = append(names, name)
	}
	if rows.Err() != nil || len(names) != len(ids) {
		return "", unavailable()
	}
	return description + " · " + strings.Join(names, "、"), nil
}

func (provider) ValidateBindings(_ in.Subject, _ string, associations map[string]string, bindings map[string]in.Binding) map[string]string {
	bad := map[string]string{}
	for _, code := range []string{a.DeviceCreate, a.DeviceImport} {
		b, ok := bindings[code]
		if !ok {
			continue
		}
		read := bindings[a.DeviceRead]
		if b.Generation != associations[code] || len(b.Groups) != 1 || len(b.Groups[0].Conditions) != 1 || b.Groups[0].Conditions[0].ScopeCode != a.CreatedDevices ||
			read.Generation != associations[a.DeviceRead] || !slices.ContainsFunc(read.Groups, func(g in.Group) bool {
			return len(g.Conditions) == 1 && (g.Conditions[0].ScopeCode == a.AllDevices || g.Conditions[0].ScopeCode == a.CreatedDevices)
		}) {
			bad[code] = "groups"
		}
	}
	for _, code := range []string{a.MaterialPreview, a.MaterialDownload, a.MaterialHistory} {
		b, ok := bindings[code]
		if !ok {
			continue
		}
		if b.Generation == "" || b.Generation != associations[code] || !validSourceBinding(b, associations, bindings) {
			bad[code] = "groups"
		}
	}
	return bad
}

func (provider) Notices(actions, scopes map[string]bool) []string {
	var notices []string
	if actions[a.BindModel] && actions[a.UnbindModel] {
		notices = append(notices, "同时具备解除和补关联时，可在重叠的设备范围内先解除、再关联其他型号。")
	}
	if (scopes[a.ModelViaDevice] || len(scopes) == 0 && (actions[a.MaterialPreview] || actions[a.MaterialDownload] || actions[a.MaterialHistory])) &&
		(actions[a.DeviceCreate] || actions[a.DeviceImport] || actions[a.BindModel] || actions[a.ReplaceModel]) {
		notices = append(notices, "登记、补关联或更正型号后，若符合经设备访问的授权，可能获得新型号的公共资料访问权。")
	}
	if actions[a.MaterialHistory] {
		if !actions[a.MaterialPreview] && !actions[a.MaterialDownload] {
			notices = append(notices, "可看版本记录，不能读取旧版文件。")
		} else {
			notices = append(notices, "读取旧版文件要求历史权与预览或下载权在同一条授权内且来源一致。")
		}
	}
	if actions[a.TypeMove] || actions[a.TypeSplit] || actions[a.TypeDisable] || actions[a.ModelCorrect] || actions[a.ModelClassify] || actions[a.ModelUpdate] || actions[a.ModelDisable] {
		notices = append(notices, "目录或身份资料变更影响所有关联设备，数量仅显示你有权查看的部分。")
	}
	if actions[a.ConnectionManage] {
		notices = append(notices, "更换须在同一条授权中同时覆盖采集仪、原设备和新设备。分散授权不能合并更换。")
	}
	if actions[a.ChannelManage] || actions[a.MetricManage] {
		notices = append(notices, "同时变更通道及指标，或影响既有接线时，相应动作须在同一条授权内满足。")
	}
	return notices
}
