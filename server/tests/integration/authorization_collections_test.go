//go:build integration

package integration

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	d "stone-links/server/internal/modules/identity/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// The adapter owns the columns. All identifiers supplied by the plan remain
// bound values, including when an aggregate or a write adds its own filter.
func collectionPredicate(plan in.Plan) (string, []any, error) {
	var args []any
	join := func(op string) func([]string) string {
		return func(x []string) string { return "(" + strings.Join(x, op) + ")" }
	}
	query, err := in.Filter(plan, func(c in.Condition) (string, error) {
		if c.ScopeCode == "capacity.item.all" && c.Parameters.None != nil {
			return "TRUE", nil
		}
		if c.ScopeCode != "capacity.item.condition_1" || c.Parameters.IdentifierList == nil {
			return "", d.Fail("SCOPE_STALE")
		}
		args = append(args, c.Parameters.IdentifierList.Values)
		return fmt.Sprintf("id=ANY($%d::text[])", len(args)), nil
	}, join(" AND "), join(" OR "))
	return query, args, err
}

func TestSC11SC12RestrictedCollectionConsumers(t *testing.T) {
	f, _, _ := isolatedCatalog(t)
	f.exec("ALTER TABLE choices ADD COLUMN edited boolean NOT NULL DEFAULT false")
	f.exec("GRANT UPDATE(edited) ON choices TO stone_app")
	const edit = "capacity.item.op_002"
	const editRPC = "/capacity.v1.Items/Apply002"
	who := in.UserSubject(f.u.ID)
	primary := f.role("集合读写", subjectAction, edit)
	secondary := f.role("重叠只读", subjectAction)
	g1 := f.commit(grantTo(primary, f.u.ID, quantityBinding(subjectAction, 1, 1, 2), quantityBinding(edit, 1, 1, 1))).Grant
	g2 := f.commit(grantTo(secondary, f.u.ID, quantityBinding(subjectAction, 1, 1, 3))).Grant
	inspection := f.manage(f.admin, "InspectAccess", in.Request{Subject: who, PermissionCode: subjectAction, TargetRef: &in.TargetRef{Domain: "capacity.item", ID: "001"}}, "").Inspection
	var ids []string
	for _, m := range inspection.MatchedSources {
		ids = append(ids, m.GrantID)
	}
	if len(ids) != 2 || !slices.Contains(ids, g1.ID) || !slices.Contains(ids, g2.ID) {
		t.Fatalf("missing sources %v", ids)
	}
	_, _, err := collectionPredicate(in.Plan{})
	expect(t, err, "FORBIDDEN")
	check(t, f.service.Execute(ctx, who, 1, actionRPC, false, func(v in.View, p in.Plan) error {
		predicate, args, err := collectionPredicate(p)
		if err != nil {
			return err
		}
		tx := v.Native().(*sql.Tx)
		// Group after the permitted set is selected. An unrestricted aggregate
		// would count all 101 rows. Joining one row per source would count five.
		var groups string
		if err = tx.QueryRowContext(ctx, "SELECT string_agg(k||'='||n,',' ORDER BY k) FROM (SELECT id::int%2 AS k,count(*) AS n FROM choices WHERE "+predicate+" GROUP BY k) permitted", args...).Scan(&groups); err != nil {
			return err
		}
		if groups != "0=1,1=2" {
			t.Fatal("incorrect grouped count", groups)
		}
		for _, tc := range []struct{ label, extra, want string }{
			{"list", "", "001,002,003"},
			{"suggest", " AND strpos(id,'00')>0", "001,002,003"},
			{"selector", " AND id IN ('002','004')", "002"},
		} {
			var got string
			if err = tx.QueryRowContext(ctx, "SELECT string_agg(id,',' ORDER BY id) FROM choices WHERE "+predicate+tc.extra, args...).Scan(&got); err != nil {
				return err
			}
			if got != tc.want {
				t.Fatal(tc.label, got)
			}
			t.Logf("SC11 SC12 %s=%s", tc.label, got)
		}
		for _, id := range []string{"001", "004", "999"} {
			var got string
			err = tx.QueryRowContext(ctx, "SELECT id FROM choices WHERE "+predicate+fmt.Sprintf(" AND id=$%d", len(args)+1), append(args, id)...).Scan(&got)
			if id == "001" {
				if err != nil || got != id {
					t.Fatal("missing permitted detail", err)
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("detail disclosure", id, err)
			}
		}
		t.Logf("SC11 SC12 groups=%s sources=%v empty-plan=FORBIDDEN hidden=absent", groups, ids)
		return nil
	}))
	batch := func(targets ...string) error {
		return f.service.Execute(ctx, who, 1, editRPC, true, func(v in.View, p in.Plan) error {
			predicate, args, err := collectionPredicate(p)
			if err != nil {
				return err
			}
			tx := v.Native().(*sql.Tx)
			result, err := tx.ExecContext(ctx, "UPDATE choices SET edited=true WHERE "+predicate+fmt.Sprintf(" AND id=ANY($%d::text[])", len(args)+1), append(args, targets)...)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n != int64(len(targets)) {
				return d.Fail("FORBIDDEN")
			}
			return nil
		})
	}
	expect(t, batch("001", "002"), "FORBIDDEN")
	f.expectCount(0, "SELECT count(*) FROM choices WHERE edited")
	expect(t, batch("999"), "FORBIDDEN")
	f.expectCount(0, "SELECT count(*) FROM choices WHERE edited")
	check(t, batch("001"))
	f.expectCount(1, "SELECT count(*) FROM choices WHERE edited AND id='001'")
	t.Log("SC12 write [001,002] forbidden, persisted=0, absent=0, authorized [001] persisted=1")
}
