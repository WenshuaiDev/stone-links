package a

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
	api "stone-links/server/tests/fixtures/a/gen/sample_a/v1"
	sql "stone-links/server/tests/fixtures/support"
)

const (
	module = "sample_a"
	domain = module + ".record"
	rpc    = "/sample_a.v1.DataService/"
)

type adapter struct{}

func New() sql.Module {
	def := access.Module{Module: module, Version: 1, RPCs: map[string]string{}}
	for _, v := range [][2]string{{"all", "NONE"}, {"by_id", "IDENTIFIER_LIST"}, {"by_category", "IDENTIFIER_LIST"}, {"owned_by_me", "NONE"}, {"created_between", "TIME_RANGE"}} {
		s := sql.Scope(module, domain, v[0], v[1])
		if v[0] == "all" {
			s.Capabilities = append(s.Capabilities, "ALL")
		}
		def.Scopes = append(def.Scopes, s)
	}
	for i, name := range []string{"read", "update", "export", "create", "delete", "transfer"} {
		p := sql.Permission(module, domain, name)
		p.SortOrder = int32(i + 1)
		switch name {
		case "update", "export":
			p.Dependencies = []string{domain + ".read"}
		case "transfer", "create":
			p.InspectionMode = "INSPECTION_MODE_" + strings.ToUpper(name)
			p.ContextFields = []access.ContextField{{Name: "category", Label: "目标分类", ParameterType: "PARAMETER_TYPE_IDENTIFIER", Required: true, Domain: module + ".category"}}
			if name == "transfer" {
				p.Dependencies = []string{domain + ".update"}
			}
		}
		def.Permissions = append(def.Permissions, p)
		method := strings.ToUpper(name[:1]) + name[1:]
		if name == "read" {
			method = "List"
		}
		def.RPCs[rpc+method] = p.Code
	}
	// Independent, assignable record capabilities for the count boundary.
	// They add no new HTTP entry points.
	for i := 1; i <= 101; i++ {
		item := sql.Permission(module, domain, fmt.Sprintf("op_%03d", i))
		item.SortOrder = int32(100 + i)
		def.Permissions = append(def.Permissions, item)
	}
	return sql.Module{Definition: in.Extension{Definition: def, Provider: adapter{}}, AuditField: "record_id", Service: api.File_sample_a_v1_records_proto.Services().Get(0), Methods: map[string]sql.Endpoint{
		rpc + "List": list, rpc + "Export": list, rpc + "Update": mutate, rpc + "Create": mutate, rpc + "Transfer": mutate, rpc + "Delete": mutate,
	}}
}
func (adapter) Revision(ctx context.Context, v in.View, _ in.Subject) (string, error) {
	var n string
	err := sql.Tx(v).QueryRowContext(ctx, "SELECT revision::text FROM sample_a.facts WHERE id=1").Scan(&n)
	return n, err
}
func (adapter) Describe(_ context.Context, _ in.View, c in.Condition) (string, error) {
	return strings.TrimPrefix(c.ScopeCode, domain+"."), nil
}
func (adapter) Options(ctx context.Context, v in.View, _ in.Subject, _ string, def access.ScopeDefinition, search string, page, size int32) ([]access.Option, int64, error) {
	q := "SELECT id AS value,name AS label FROM sample_a.records WHERE status='active'"
	if def.Code == domain+".by_category" {
		q = "SELECT * FROM (VALUES ('X','X'),('Y','Y')) AS categories(value,label)"
	} else if def.Code != domain+".by_id" {
		return nil, 0, sql.Invalid()
	}
	filtered := " FROM (" + q + ") options WHERE strpos(lower(label),lower($1))>0 OR strpos(lower(value),lower($1))>0"
	var n int64
	tx := sql.Tx(v)
	if err := tx.QueryRowContext(ctx, "SELECT count(*)"+filtered, search).Scan(&n); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT value,label"+filtered+" ORDER BY value LIMIT $2 OFFSET $3", search, size, (page-1)*size)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var result []access.Option
	for rows.Next() {
		var item access.Option
		if err = rows.Scan(&item.Value, &item.Label); err != nil {
			return nil, 0, err
		}
		result = append(result, item)
	}
	return result, n, rows.Err()
}
func (adapter) Validate(ctx context.Context, v in.View, _, _ in.Subject, c in.Condition) (in.Condition, error) {
	if c.ScopeCode != domain+".by_id" && c.ScopeCode != domain+".by_category" {
		return c, nil
	}
	if c.Parameters.IdentifierList == nil {
		return c, sql.Stale()
	}
	values := c.Parameters.IdentifierList.Values
	var valid []string
	if c.ScopeCode == domain+".by_category" {
		for _, value := range values {
			if value == "X" || value == "Y" {
				valid = append(valid, value)
			}
		}
	} else {
		rows, err := sql.Tx(v).QueryContext(ctx, "SELECT id FROM sample_a.records WHERE id=ANY($1::text[]) AND status='active' ORDER BY id", values)
		if err != nil {
			return c, err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				return c, err
			}
			valid = append(valid, id)
		}
		if err = rows.Err(); err != nil {
			return c, err
		}
	}
	if len(valid) == 0 {
		return c, sql.Stale()
	}
	c.Parameters.IdentifierList = &in.Values{Values: valid}
	return c, nil
}
func leaf(args *sql.Args, s in.Subject, c in.Condition) (string, error) {
	switch c.ScopeCode {
	case domain + ".all":
		return "TRUE", nil
	case domain + ".owned_by_me":
		return "owner_id=" + args.Bind(s.ID), nil
	case domain + ".created_between":
		if x := c.Parameters.TimeRange; x != nil {
			return "(created_at>=" + args.Bind(x.From) + "::timestamptz AND created_at<" + args.Bind(x.Until) + "::timestamptz)", nil
		}
	case domain + ".by_id", domain + ".by_category":
		if x := c.Parameters.IdentifierList; x != nil && len(x.Values) > 0 {
			field := "id"
			if c.ScopeCode == domain+".by_category" {
				field = "category_id"
			}
			return field + "=ANY(" + args.Bind(x.Values) + "::text[])", nil
		}
	}
	return "", sql.Stale()
}
func (adapter) Match(ctx context.Context, v in.View, s in.Subject, c in.Condition, target in.TargetRef, fields []in.ContextValue) (bool, error) {
	var args sql.Args
	test, err := leaf(&args, s, c)
	if err != nil {
		return false, err
	}
	from := "sample_a.records"
	where := "status='active' AND id=" + args.Bind(target.ID)
	if len(fields) == 1 && fields[0].Name == "category" && fields[0].Value.Identifier != nil {
		category := *fields[0].Value.Identifier
		if category != "X" && category != "Y" {
			return false, nil
		}
		if target.ID == "" {
			args = args[:len(args)-1]
			from = "(SELECT ''::text id," + args.Bind(category) + "::text category_id," + args.Bind(s.ID) + "::text owner_id,clock_timestamp() created_at) candidate"
			where = "TRUE"
		} else {
			from = "(SELECT id," + args.Bind(category) + "::text category_id,owner_id,created_at,status FROM sample_a.records) candidate"
		}
	}
	var ok bool
	err = sql.Tx(v).QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM "+from+" WHERE "+where+" AND "+test+")", args...).Scan(&ok)
	return ok, err
}
func filter(p in.Plan, args *sql.Args) (string, error) {
	if !strings.HasPrefix(p.PermissionCode, domain+".") {
		return "", sql.Invalid()
	}
	return sql.Where(p, func(c in.Condition) (string, error) { return leaf(args, p.Subject, c) })
}
func list(ctx context.Context, v in.View, p in.Plan, input proto.Message) (proto.Message, error) {
	var args sql.Args
	where, err := filter(p, &args)
	if err != nil {
		return nil, err
	}
	var target, category string
	size := int32(100)
	switch r := input.(type) {
	case *api.ListRequest:
		target, category = r.GetRecordId(), r.GetCategory()
		if r.CreatedFrom != nil && r.CreatedUntil != nil && !r.CreatedFrom.AsTime().Before(r.CreatedUntil.AsTime()) {
			return nil, sql.Invalid()
		}
		if r.CreatedFrom != nil {
			where += " AND created_at>=" + args.Bind(r.CreatedFrom.AsTime())
		}
		if r.CreatedUntil != nil {
			where += " AND created_at<" + args.Bind(r.CreatedUntil.AsTime())
		}
		if r.PageSize != nil {
			size = *r.PageSize
		}
	case *api.ExportRequest:
		target = r.GetRecordId()
	default:
		return nil, sql.Invalid()
	}
	if target != "" {
		where += " AND id=" + args.Bind(target)
	}
	if category != "" {
		where += " AND category_id=" + args.Bind(category)
	}
	if size < 1 || size > 100 {
		return nil, sql.Invalid()
	}
	// Page controls use the very same subject, time and transaction as the
	// row filter. A later write still has to authorize its actual target.
	actions := "ARRAY[" + args.Bind(p.PermissionCode) + "::text"
	if _, ok := input.(*api.ListRequest); ok {
		for _, action := range []string{"update", "delete", "export"} {
			code := domain + "." + action
			if other, exists := p.Related[code]; exists {
				predicate, e := filter(other, &args)
				if e != nil {
					return nil, e
				}
				actions += ",CASE WHEN " + predicate + " THEN " + args.Bind(code) + "::text END"
			}
		}
	}
	actions = "array_remove(" + actions + "],NULL)"
	rows, err := sql.Tx(v).QueryContext(ctx, "SELECT id,name,count(*) OVER (),array_to_string("+actions+",',') FROM sample_a.records WHERE status='active' AND "+where+" ORDER BY id LIMIT "+args.Bind(size), args...)
	if err != nil {
		return nil, sql.Dependency()
	}
	defer rows.Close()
	result := &api.ListResponse{}
	for rows.Next() {
		item := &api.Record{}
		var allowed string
		if err = rows.Scan(&item.Id, &item.Name, &result.Total, &allowed); err != nil {
			return nil, sql.Dependency()
		}
		item.AllowedActions = strings.Split(allowed, ",")
		result.Records = append(result.Records, item)
	}
	if rows.Err() != nil {
		return nil, sql.Dependency()
	}
	if target != "" && len(result.Records) != 1 {
		return nil, sql.Missing()
	}
	if _, ok := input.(*api.ExportRequest); ok {
		if result.Total > int64(size) {
			return nil, sql.Invalid()
		}
		return &api.ExportResponse{Records: result.Records}, nil
	}
	return result, nil
}
func mutate(ctx context.Context, v in.View, p in.Plan, input proto.Message) (proto.Message, error) {
	tx := sql.Tx(v)
	var rev int64
	if tx.QueryRowContext(ctx, "SELECT revision FROM sample_a.facts WHERE id=1 FOR UPDATE").Scan(&rev) != nil {
		return nil, sql.Dependency()
	}
	var args sql.Args
	where, err := filter(p, &args)
	if err != nil {
		return nil, err
	}
	var query string
	var reply proto.Message
	switch r := input.(type) {
	case *api.UpdateRequest:
		query = "UPDATE sample_a.records SET name=" + args.Bind(r.Name) + " WHERE status='active' AND id=" + args.Bind(r.RecordId) + " AND " + where
		reply = &api.UpdateResponse{}
	case *api.DeleteRequest:
		query = "UPDATE sample_a.records SET status='deleted' WHERE status='active' AND id=" + args.Bind(r.RecordId) + " AND " + where
		reply = &api.DeleteResponse{}
	case *api.CreateRequest:
		if r.Category != "X" && r.Category != "Y" {
			return nil, sql.Invalid()
		}
		id := uuid.NewString()
		query = "INSERT INTO sample_a.records(id,name,category_id,owner_id,created_at) SELECT * FROM (SELECT " + args.Bind(id) + "::text id," + args.Bind(r.Name) + "::text name," + args.Bind(r.Category) + "::text category_id," + args.Bind(p.Subject.ID) + "::text owner_id,clock_timestamp() created_at) candidate WHERE " + where
		reply = &api.CreateResponse{RecordId: id}
	case *api.TransferRequest:
		if r.Category != "X" && r.Category != "Y" {
			return nil, sql.Invalid()
		}
		id, category := args.Bind(r.RecordId), args.Bind(r.Category)
		query = "UPDATE sample_a.records SET category_id=" + category + " WHERE id=" + id + " AND status='active' AND " + where +
			" AND EXISTS(SELECT 1 FROM (SELECT id," + category + "::text category_id,owner_id,created_at FROM sample_a.records WHERE id=" + id + ") candidate WHERE " + where + ")"
		reply = &api.TransferResponse{}
	default:
		return nil, sql.Invalid()
	}
	if err = sql.Changed(tx.ExecContext(ctx, query, args...)); err != nil {
		return nil, err
	}
	if err = sql.Changed(tx.ExecContext(ctx, "UPDATE sample_a.facts SET revision=revision+1 WHERE id=1")); err != nil {
		return nil, err
	}
	return reply, nil
}
