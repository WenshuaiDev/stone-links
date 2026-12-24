package postgres

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgconn"

	d "stone-links/server/internal/modules/device/domain"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func (s Store) LockDuplicates(keys ...string) error {
	slices.Sort(keys)
	for _, k := range slices.Compact(keys) {
		if k != "" {
			if err := s.Lock("duplicate:" + k); err != nil {
				return err
			}
		}
	}
	return nil
}

func taken() error {
	return &in.Error{Reason: "STATE_CONFLICT", DetailCode: "CODE_TAKEN", Field: "deviceCode"}
}
func unique(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		switch pg.ConstraintName {
		case "devices_code":
			return taken()
		case "device_groups_name":
			return &in.Error{Reason: "STATE_CONFLICT", DetailCode: "GROUP_NAME_TAKEN", Field: "name"}
		}
	}
	return err
}

func (s Store) Occupied(codes []string, except string) (map[string]bool, error) {
	result := map[string]bool{}
	if len(codes) == 0 {
		return result, nil
	}
	rows, err := s.rows(`SELECT device_code FROM devices WHERE deleted_at IS NULL
 AND device_code=ANY($1::text[]) AND id IS DISTINCT FROM nullif($2,'')::uuid`, codes, except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var code string
		if err = rows.Scan(&code); err != nil {
			return nil, err
		}
		result[code] = true
	}
	return result, rows.Err()
}

// Duplicate checks must include hidden records. The caller keeps only the
// digest of their IDs and versions. A second authorized query loads labels.
type Match struct {
	ID      string
	Version int64
}

func (s Store) Duplicates(profiles []d.Profile, except, batch string) (map[string][]Match, error) {
	result := map[string][]Match{}
	var makers, serials []string
	seen := map[string]bool{}
	for _, p := range profiles {
		k := p.DuplicateKey()
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		maker, serial := p.Key()
		makers = append(makers, maker)
		serials = append(serials, serial)
	}
	if len(makers) == 0 {
		return result, nil
	}
	// A successful sibling changes its own version. If the device already
	// matched before binding, compare its original version with the preview.
	// Newly introduced matches were explicitly confirmed as intra-batch
	// duplicates. Any later external edit must still invalidate the preview.
	rows, err := s.rows(`SELECT d.manufacturer_key,d.serial_key,d.id,
 CASE WHEN b.device_id IS NULL THEN d.version ELSE b.version-1 END FROM
 unnest($1::text[],$2::text[]) pairs(maker,serial)
 JOIN (
   SELECT manufacturer_key,serial_key,id,version,deleted_at FROM devices WHERE status='RETIRED'
   UNION ALL
   SELECT manufacturer_key,serial_key,id,version,deleted_at FROM devices WHERE status<>'RETIRED' AND model_id IS NULL
   UNION ALL
   SELECT m.manufacturer_key,d.serial_key,d.id,d.version,d.deleted_at FROM devices d JOIN device_models m ON d.model_id=m.id
     WHERE d.status<>'RETIRED' AND m.deleted_at IS NULL
 ) d ON d.manufacturer_key=pairs.maker AND d.serial_key=pairs.serial
 LEFT JOIN device_batch_items b ON b.batch_id=nullif($4,'')::uuid
   AND b.device_id=d.id AND b.result='SUCCESS' AND b.version=d.version
 WHERE d.deleted_at IS NULL AND d.id IS DISTINCT FROM nullif($3,'')::uuid
   AND (b.device_id IS NULL OR b.same_duplicate_key)
 ORDER BY d.id`, makers, serials, except, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var maker, serial string
		var match Match
		if err = rows.Scan(&maker, &serial, &match.ID, &match.Version); err != nil {
			return nil, err
		}
		k := maker + "\x1f" + serial
		result[k] = append(result[k], match)
	}
	return result, rows.Err()
}

func (s Store) Register(p d.Profile, actor, name string, reserved map[string]bool) (string, string, error) {
	for {
		code := p.Code
		if code == "" {
			var n int64
			if err := s.row("SELECT nextval('device_code_seq')").Scan(&n); err != nil {
				return "", "", err
			}
			code = fmt.Sprintf("DEV-%08d", n)
			if reserved[code] {
				continue
			}
		}
		var id string
		err := s.row(`INSERT INTO devices(device_code,name,direct_type_id,direct_manufacturer,model_id,serial_number,remark,
   created_by,updated_by,created_by_name,updated_by_name)
   VALUES ($1,$2,CASE WHEN $5='' THEN $3::uuid END,CASE WHEN $5='' THEN nullif($4,'') END,nullif($5,'')::uuid,nullif($6,''),nullif($7,''),$8,$8,$9,$9)
   ON CONFLICT (device_code) WHERE deleted_at IS NULL DO NOTHING RETURNING id`,
			code, p.Name, p.TypeID, p.Manufacturer, p.ModelID, p.SerialNumber, p.Remark, actor, name).Scan(&id)
		if err == sql.ErrNoRows {
			if p.Code != "" {
				return "", "", taken()
			}
			continue
		}
		if err != nil {
			return "", "", err
		}
		return id, code, nil
	}
}

func (s Store) Edit(x Device, p d.Profile, actor, name string) error {
	return unique(s.one(`UPDATE devices SET device_code=$1,name=$2,direct_type_id=CASE WHEN $5='' THEN $3::uuid END,direct_manufacturer=CASE WHEN $5='' THEN nullif($4,'') END,
 model_id=nullif($5,'')::uuid,serial_number=nullif($6,''),remark=nullif($7,''),updated_by=$8,updated_by_name=$9,
 version=version+1,updated_at=clock_timestamp() WHERE id=$10 AND version=$11 AND deleted_at IS NULL
 AND status<>'RETIRED' AND (device_code=$1 OR (status='PENDING' AND first_enabled_at IS NULL))`,
		p.Code, p.Name, p.TypeID, p.Manufacturer, p.ModelID, p.SerialNumber, p.Remark, actor, name, x.ID, x.Version))
}
func (s Store) Transition(x Device, action, actor, name, reason string) error {
	args := []any{actor, name, x.ID, x.Version}
	var fields, allowed string
	switch action {
	case d.Enable:
		fields = "status='ENABLED',first_enabled_at=coalesce(first_enabled_at,clock_timestamp())"
		allowed = "status IN ('PENDING','DISABLED')"
	case d.Disable:
		fields = "status='DISABLED'"
		allowed = "status='ENABLED'"
	case d.Retire:
		groups, err := json.Marshal(append([]GroupLabel{}, x.Groups...))
		if err != nil {
			return err
		}
		fields = "status='RETIRED',retired_at=clock_timestamp(),retired_by=$1,retired_by_name=$2,retire_reason=$5,retired_groups=$6,retired_catalog=$7"
		allowed = "status IN ('PENDING','DISABLED') AND NOT device_wired(id)"
		snapshot, err := json.Marshal(map[string]any{"typeId": x.TypeID, "pathIds": x.PathIDs, "pathNames": x.PathNames, "modelId": x.ModelID,
			"modelName": x.ModelName, "modelCode": x.ModelCode, "vendorModel": x.VendorModel, "hardwareVersion": x.HardwareVersion,
			"manufacturer": x.Manufacturer, "stamp": x.Stamp, "updatedAt": x.CatalogUpdated})
		if err != nil {
			return err
		}
		args = append(args, reason, groups, snapshot)
	case d.Delete:
		fields = "deleted_by=$1,deleted_at=clock_timestamp()"
		allowed = `status='PENDING' AND first_enabled_at IS NULL
   AND NOT EXISTS(SELECT 1 FROM device_group_members m WHERE m.device_id=devices.id)
   AND NOT EXISTS(SELECT 1 FROM device_references r WHERE r.device_id=devices.id)
   AND NOT device_acquisition_used(devices.id)`
	default:
		return errors.New("unknown device transition")
	}
	return s.one("UPDATE devices SET updated_by=$1,updated_by_name=$2,updated_at=clock_timestamp(),version=version+1,"+fields+
		" WHERE id=$3 AND version=$4 AND deleted_at IS NULL AND "+allowed, args...)
}

func (s Store) AddGroup(name, description, actor string) (string, error) {
	var id string
	if err := s.row(`INSERT INTO device_groups(name,description,created_by,updated_by)
 VALUES ($1,nullif($2,''),$3,$3) RETURNING id`, name, description, actor).Scan(&id); err != nil {
		return "", unique(err)
	}
	return id, nil
}
func (s Store) EditGroup(g Group, name, description, actor string) error {
	return unique(s.one(`UPDATE device_groups SET name=$1,description=nullif($2,''),updated_by=$3,
 updated_at=clock_timestamp(),version=version+1 WHERE id=$4 AND version=$5 AND deleted_at IS NULL`, name, description, actor, g.ID, g.Version))
}
func (s Store) DeleteGroup(g Group, actor string) error {
	return s.one(`UPDATE device_groups SET deleted_by=$1,updated_by=$1,deleted_at=clock_timestamp(),
 updated_at=clock_timestamp(),version=version+1 WHERE id=$2 AND version=$3 AND member_revision=$4 AND deleted_at IS NULL
 AND NOT EXISTS (SELECT 1 FROM device_group_members m WHERE m.group_id=device_groups.id)`, actor, g.ID, g.Version, g.MemberRevision)
}
func (s Store) Transfer(x Device, g Group, actor string, join bool) error {
	var err error
	if join {
		err = s.one("INSERT INTO device_group_members(group_id,device_id,joined_by) VALUES ($1,$2,$3)", g.ID, x.ID, actor)
	} else {
		err = s.one("DELETE FROM device_group_members WHERE group_id=$1 AND device_id=$2", g.ID, x.ID)
	}
	if err != nil {
		return err
	}
	if err = s.one(`UPDATE devices SET membership_version=membership_version+1
 WHERE id=$1 AND membership_version=$2 AND deleted_at IS NULL AND (NOT $3 OR status<>'RETIRED')`, x.ID, x.MembershipVersion, join); err != nil {
		return err
	}
	return s.one(`UPDATE device_groups SET member_revision=member_revision+1
 WHERE id=$1 AND version=$2 AND deleted_at IS NULL`, g.ID, g.Version)
}
