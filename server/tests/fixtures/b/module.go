package b

import (
	"context"
	"strings"

	"google.golang.org/protobuf/proto"

	"stone-links/server/internal/access"
	in "stone-links/server/internal/modules/identity/port/inbound"
	api "stone-links/server/tests/fixtures/b/gen/sample_b/v1"
	sql "stone-links/server/tests/fixtures/support"
)

const (
	module = "sample_b"
	domain = module + ".entry"
	rpc    = "/sample_b.v1.DataService/"
)

type adapter struct{}

func New() sql.Module {
	def := access.Module{Module: module, Version: 1, Editors: []string{module + ".attribute"}, RPCs: map[string]string{rpc + "List": domain + ".read", rpc + "Update": domain + ".update"}}
	level := sql.Scope(module, domain, "by_level", "ENUM")
	level.Options = []access.Option{{Value: "L1", Label: "L1"}, {Value: "L2", Label: "L2"}}
	score := sql.Scope(module, domain, "score_between", "NUMBER_RANGE")
	score.Constraints.Precision = 6
	attribute := sql.Scope(module, domain, "by_attribute", "STRING")
	attribute.EditorKey = module + ".attribute"
	all := sql.Scope(module, domain, "all", "NONE")
	all.Capabilities = append(all.Capabilities, "ALL")
	all.ManagedOnly = true
	def.Scopes = []access.ScopeDefinition{level, score, attribute, all}
	read, update := sql.Permission(module, domain, "read"), sql.Permission(module, domain, "update")
	update.Dependencies = []string{read.Code}
	def.Permissions = []access.Permission{read, update}
	return sql.Module{Definition: in.Extension{Definition: def, Provider: adapter{}}, AuditField: "entry_id", Service: api.File_sample_b_v1_entries_proto.Services().Get(0), Methods: map[string]sql.Endpoint{rpc + "List": list, rpc + "Update": updateEntry}}
}
func (adapter) Validate(_ context.Context, _ in.View, _, _ in.Subject, c in.Condition) (in.Condition, error) {
	if c.ScopeCode == domain+".by_attribute" {
		x := c.Parameters.StringValue
		if x == nil || *x != "red" && *x != "blue" {
			return c, sql.Stale()
		}
	}
	return c, nil
}
func (adapter) Revision(ctx context.Context, v in.View, _ in.Subject) (string, error) {
	var n string
	err := sql.Tx(v).QueryRowContext(ctx, "SELECT revision::text FROM sample_b.facts WHERE id=1").Scan(&n)
	return n, err
}
func (adapter) Describe(_ context.Context, _ in.View, c in.Condition) (string, error) {
	return strings.TrimPrefix(c.ScopeCode, domain+"."), nil
}
func (adapter) Options(_ context.Context, _ in.View, _ in.Subject, _ string, def access.ScopeDefinition, key string, page, size int32) ([]access.Option, int64, error) {
	var items []access.Option
	for _, x := range def.Options {
		if strings.Contains(x.Label, key) {
			items = append(items, x)
		}
	}
	n := int32(len(items))
	return items[min(n, (page-1)*size):min(n, page*size)], int64(n), nil
}
func leaf(args *sql.Args, c in.Condition) (string, error) {
	switch c.ScopeCode {
	case domain + ".all":
		if c.Parameters.None != nil {
			return "TRUE", nil
		}
	case domain + ".by_level":
		if x := c.Parameters.EnumValue; x != nil {
			return "level=" + args.Bind(*x), nil
		}
	case domain + ".by_attribute":
		if x := c.Parameters.StringValue; x != nil {
			return "attributes->>'color'=" + args.Bind(*x), nil
		}
	case domain + ".score_between":
		if r := c.Parameters.NumberRange; r != nil {
			return "(score>=" + args.Bind(r.From) + "::numeric AND score<" + args.Bind(r.Until) + "::numeric)", nil
		}
	}
	return "", sql.Stale()
}
func (adapter) Match(ctx context.Context, v in.View, _ in.Subject, c in.Condition, target in.TargetRef, _ []in.ContextValue) (bool, error) {
	args := sql.Args{target.ID}
	where, err := leaf(&args, c)
	if err != nil {
		return false, err
	}
	var ok bool
	err = sql.Tx(v).QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sample_b.entries WHERE id=$1 AND "+where+")", args...).Scan(&ok)
	return ok, err
}
func list(ctx context.Context, v in.View, p in.Plan, input proto.Message) (proto.Message, error) {
	if p.PermissionCode != domain+".read" {
		return nil, sql.Invalid()
	}
	id := input.(*api.ListRequest).GetEntryId()
	var args sql.Args
	where, err := sql.Where(p, func(c in.Condition) (string, error) { return leaf(&args, c) })
	if err != nil {
		return nil, err
	}
	if id != "" {
		where += " AND id=" + args.Bind(id)
	}
	rows, err := sql.Tx(v).QueryContext(ctx, "SELECT id,title,count(*) OVER () FROM sample_b.entries WHERE "+where+" ORDER BY id LIMIT 100", args...)
	if err != nil {
		return nil, sql.Dependency()
	}
	defer rows.Close()
	result := &api.ListResponse{}
	for rows.Next() {
		e := &api.Entry{}
		if rows.Scan(&e.Id, &e.Title, &result.Total) != nil {
			return nil, sql.Dependency()
		}
		result.Entries = append(result.Entries, e)
	}
	if rows.Err() != nil {
		return nil, sql.Dependency()
	}
	if id != "" && result.Total == 0 {
		return nil, sql.Missing()
	}
	return result, nil
}
func updateEntry(ctx context.Context, v in.View, p in.Plan, input proto.Message) (proto.Message, error) {
	if p.PermissionCode != domain+".update" {
		return nil, sql.Invalid()
	}
	r := input.(*api.UpdateRequest)
	args := sql.Args{r.EntryId, r.Title}
	where, err := sql.Where(p, func(c in.Condition) (string, error) { return leaf(&args, c) })
	if err != nil {
		return nil, err
	}
	err = sql.Changed(sql.Tx(v).ExecContext(ctx, "UPDATE sample_b.entries SET title=$2 WHERE id=$1 AND "+where, args...))
	return &api.UpdateResponse{}, err
}
