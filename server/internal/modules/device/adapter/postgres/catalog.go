package postgres

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

// Structural and identity changes take the exclusive counterpart first.
// Device writes retain a shared lock until the enclosing audited commit.
func (s Store) LockCatalog() error {
	return s.exec("SELECT pg_advisory_xact_lock_shared(hashtextextended('catalog',71204))")
}

type Option struct {
	d.Profile
	Version   int64
	Available bool
}

type scanner interface{ Scan(...any) error }

func scanOption(row scanner) (Option, error) {
	var c Option
	var ids, names []byte
	err := row.Scan(&c.TypeID, &ids, &names, &c.ModelID, &c.ModelCode, &c.ModelName, &c.Manufacturer, &c.VendorModel, &c.HardwareVersion, &c.Stamp, &c.Version, &c.Available, &c.CatalogUpdated)
	if err != nil {
		return c, err
	}
	if json.Unmarshal(ids, &c.PathIDs) != nil || json.Unmarshal(names, &c.PathNames) != nil || len(c.PathNames) == 0 || len(c.PathIDs) != len(c.PathNames) {
		return c, fmt.Errorf("invalid type path")
	}
	return c, nil
}

const typeColumns = `SELECT id,to_json(path_ids),to_json(path_names),'','','','','','',tree_stamp,version,available,path_updated_at FROM device_type_view`
const modelColumns = `SELECT type_id,to_json(path_ids),to_json(path_names),id,code,name,coalesce(manufacturer,''),coalesce(vendor_model,''),coalesce(hardware_version,''),catalog_stamp,version,available,catalog_updated_at FROM device_model_view`

func (s Store) Resolve(typeID, modelID string) (Option, error) {
	q, id, detail := typeColumns, typeID, "TYPE_UNAVAILABLE"
	if modelID != "" {
		q, id, detail = modelColumns, modelID, "MODEL_NOT_SELECTABLE"
	}
	item, err := scanOption(s.row(q+" WHERE id=$1", id))
	if err == sql.ErrNoRows || err == nil && !item.Available {
		return Option{}, &in.Error{Reason: "STATE_CONFLICT", DetailCode: detail, Field: map[bool]string{true: "modelId", false: "typeId"}[modelID != ""]}
	}
	return item, err
}

func (s Store) ResolveFile(path, code, maker, vendor string) (Option, error) {
	q := typeColumns + " WHERE upper(array_to_string(path_names,'/') COLLATE \"C\")=upper($1 COLLATE \"C\")"
	args := []any{path}
	var options []Option
	if code != "" {
		q = modelColumns + " WHERE code=upper($1 COLLATE \"C\")"
		args = []any{code}
	} else if vendor != "" {
		q = modelColumns + " WHERE manufacturer_key=upper($1 COLLATE \"C\") AND vendor_model_key=upper($2 COLLATE \"C\")"
		args = []any{maker, vendor}
	}
	rows, err := s.rows(q+" LIMIT 2", args...)
	if err != nil {
		return Option{}, err
	}
	defer rows.Close()
	for rows.Next() {
		o, err := scanOption(rows)
		if err != nil {
			return Option{}, err
		}
		options = append(options, o)
	}
	if err = rows.Err(); err != nil {
		return Option{}, err
	}
	problem := func(detail, field string) (Option, error) {
		return Option{}, &in.Error{Reason: "STATE_CONFLICT", Field: field, DetailCode: detail}
	}
	if len(options) > 1 {
		return problem("MODEL_AMBIGUOUS", "modelCode")
	}
	if len(options) == 0 || !options[0].Available {
		if vendor == "" && code == "" {
			return problem("TYPE_UNAVAILABLE", "typePath")
		}
		return problem("MODEL_NOT_SELECTABLE", "modelCode")
	}
	c := options[0]
	if path != "" && d.Fold(path) != d.Fold(strings.Join(c.PathNames, "/")) {
		return problem("MODEL_MISMATCH", "typePath")
	}
	if c.ModelID == "" {
		c.Manufacturer = maker
		c.MatchedBy = "TYPE_PATH"
	} else {
		c.MatchedBy = "MODEL_CODE"
		if code == "" {
			c.MatchedBy = "VENDOR_MODEL"
		}
		if maker != "" && d.Fold(c.Manufacturer) != d.Fold(maker) {
			return problem("MODEL_MISMATCH", "manufacturer")
		}
		if vendor != "" && d.Fold(c.VendorModel) != d.Fold(vendor) {
			return problem("MODEL_MISMATCH", "vendorModel")
		}
	}
	return c, nil
}

func (s Store) Options(p in.Plan, visible, models, browse bool, keyword, path, parent string, limit, offset int) ([]Option, int64, error) {
	var q Query
	columns := typeColumns
	if models {
		columns = modelColumns
	}
	if visible {
		if err := q.Scope(p, "d"); err != nil {
			return nil, 0, err
		}
		source := ` FROM device_projection d WHERE d.deleted_at IS NULL` + q.where()
		if models {
			columns = `SELECT DISTINCT type_id,to_jsonb(path_ids),to_jsonb(path_names),model_id,model_code,model_name,manufacturer,vendor_model,hardware_version,'',0,false,NULL::timestamptz` + source + ` AND model_id IS NOT NULL`
		} else {
			columns = `SELECT DISTINCT path_ids[n],to_jsonb(path_ids[1:n]),to_jsonb(path_names[1:n]),'','','','','','','',0,false,NULL::timestamptz` + strings.Replace(source, " d WHERE", " d CROSS JOIN LATERAL generate_subscripts(d.path_ids,1) n WHERE", 1)
		}
		q.clauses = nil
	} else {
		columns += " WHERE available"
	}
	// Filter visible labels after taking the authorized projection, never by reading the whole library.
	base := " FROM (" + columns + ") c(type_id,ids,names,model_id,code,name,maker,vendor,hardware,stamp,version,available,updated_at) WHERE TRUE"
	if browse && models {
		// Binding-only readers can navigate the paths of eligible models.
		// Do not reveal unrelated types or draft models via the tree.
		base = ` FROM (SELECT DISTINCT ids->>(n-1) AS type_id,
        (SELECT jsonb_agg(ids->j ORDER BY j) FROM generate_series(0,n-1) j) AS ids,
        (SELECT jsonb_agg(names->j ORDER BY j) FROM generate_series(0,n-1) j) AS names,
        '' AS model_id,'' AS code,'' AS name,'' AS maker,'' AS vendor,'' AS hardware,
        '' AS stamp,0 AS version,false AS available,NULL::timestamptz AS updated_at
        FROM (SELECT DISTINCT ids::jsonb AS ids,names::jsonb AS names FROM (` + columns + `) m(type_id,ids,names,model_id,code,name,maker,vendor,hardware,stamp,version,available,updated_at)) paths
        CROSS JOIN LATERAL generate_series(1,jsonb_array_length(ids)) AS n) c WHERE TRUE`
	}
	if browse && parent == "" {
		q.And("jsonb_array_length(ids::jsonb)=1")
	} else if parent != "" {
		param := q.Arg(parent)
		if models && !browse {
			q.And("ids::jsonb ? " + param)
		} else {
			q.And("ids::jsonb->>-2=" + param)
		}
	}
	full := "array_to_string(ARRAY(SELECT jsonb_array_elements_text(names::jsonb)),'/')"
	if path != "" {
		q.And("strpos(lower(" + full + "),lower(" + q.Arg(path) + "))>0")
	}
	if keyword != "" {
		q.And("strpos(lower(concat_ws(' '," + full + ",code,name,maker,vendor,hardware)),lower(" + q.Arg(keyword) + "))>0")
	}
	base += q.where()
	var total int64
	if err := s.row("SELECT count(*)"+base, q.args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.rows("SELECT type_id,ids,names,coalesce(model_id::text,''),code,name,maker,vendor,hardware,stamp,version,available,coalesce(updated_at,'epoch')"+base+" ORDER BY names::text,code,model_id,type_id LIMIT "+q.Arg(limit)+" OFFSET "+q.Arg(offset), q.args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var list []Option
	for rows.Next() {
		o, err := scanOption(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, o)
	}
	return list, total, rows.Err()
}

// Types uses the closure table once for live rows. Retired rows must use
// their frozen ancestor IDs, including nodes later moved or renamed.
func (q *Query) Types(ids []string, descendants bool) {
	param := q.Arg(ids)
	frozen := "(d.retired_catalog->>'typeId')::uuid=ANY(" + param + "::uuid[])"
	live := "=ANY(" + param + "::uuid[])"
	if descendants {
		frozen = "(d.retired_catalog->'pathIds') ?| (" + param + "::uuid[])::text[]"
		live = " IN (SELECT descendant_id FROM device_type_paths WHERE ancestor_id=ANY(" + param + "::uuid[]))"
	}
	q.And("(d.status='RETIRED' AND " + frozen + ") OR (d.status<>'RETIRED' AND (d.direct_type_id" + live +
		" OR d.model_id IN (SELECT id FROM device_models WHERE type_id" + live + ")))")
}

func (s Store) Distribution(q Query) (counts [4]int64, err error) {
	err = s.row(`SELECT count(*) FILTER(WHERE d.status='PENDING'),count(*) FILTER(WHERE d.status='ENABLED'),
 count(*) FILTER(WHERE d.status='DISABLED'),count(*) FILTER(WHERE d.status='RETIRED')`+deviceSource+q.where(), q.args...).Scan(&counts[0], &counts[1], &counts[2], &counts[3])
	return
}

func (s Store) CurrentModel(id string) (Option, error) {
	return scanOption(s.row(modelColumns+" WHERE id=$1", id))
}
