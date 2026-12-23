package postgres

import (
	d "stone-links/server/internal/modules/identity/domain"
	out "stone-links/server/internal/modules/identity/port/outbound"
	"strings"
)

func (t transaction) Audits(q out.AuditQuery) ([]d.AuditEvent, int64, error) {
	sql := " FROM authorization_audits WHERE TRUE"
	var args []any
	add := func(column string, value string) {
		if value != "" {
			sql += " AND " + column + "=?"
			args = append(args, value)
		}
	}
	add("id", q.ID)
	add("category", strings.TrimPrefix(q.Category, "AUDIT_CATEGORY_"))
	add("target_type", q.TargetType)
	add("target_id", q.TargetID)
	add("action", q.Action)
	add("result", strings.TrimPrefix(q.Result, "AUDIT_RESULT_"))
	add("request_id", q.RequestID)
	add("client_request_id", q.ClientRequestID)
	add("batch_id", q.BatchID)
	add("operation_id", q.OperationID)
	add("item_id", q.ItemID)
	add("actor_kind", strings.TrimPrefix(q.Actor.Kind, "SUBJECT_KIND_"))
	add("actor_issuer", q.Actor.Issuer)
	add("actor_id", q.Actor.ID)
	add("subject_kind", strings.TrimPrefix(q.Subject.Kind, "SUBJECT_KIND_"))
	add("subject_issuer", q.Subject.Issuer)
	add("subject_id", q.Subject.ID)
	if q.From != nil {
		sql += " AND occurred_at>=?"
		args = append(args, *q.From)
	}
	if q.Until != nil {
		sql += " AND occurred_at<?"
		args = append(args, *q.Until)
	}
	if q.Keyword != "" {
		sql += " AND strpos(lower(concat_ws(' ',action,reason,target_type,request_id)),lower(?))>0"
		args = append(args, q.Keyword)
	}
	var n int64
	if e := t.db.Raw("SELECT count(*)"+sql, args...).Row().Scan(&n); e != nil {
		return nil, 0, dbError(e)
	}
	rows, e := t.db.Raw(`SELECT id,occurred_at,request_id,coalesce(client_request_id::text,''),coalesce(actor_id::text,''),coalesce(actor_kind,'USER'),coalesce(actor_issuer,'identity'),
 coalesce(subject_id,''),coalesce(subject_kind,''),coalesce(subject_issuer,''),target_type,coalesce(target_id::text,''),action,'AUDIT_RESULT_'||result,reason,source,change_summary::text,
 version_before,version_after,coalesce(batch_id::text,''),coalesce(operation_id::text,''),coalesce(item_id::text,''),'AUDIT_CATEGORY_'||category`+sql+" ORDER BY occurred_at DESC,id DESC LIMIT ? OFFSET ?", append(args, q.Limit, q.Offset)...).Rows()
	if e != nil {
		return nil, 0, dbError(e)
	}
	defer rows.Close()
	var result []d.AuditEvent
	for rows.Next() {
		var v d.AuditEvent
		var actor, subject d.Subject
		if e = rows.Scan(&v.ID, &v.OccurredAt, &v.RequestID, &v.ClientRequestID, &actor.ID, &actor.Kind, &actor.Issuer, &subject.ID, &subject.Kind, &subject.Issuer, &v.TargetType, &v.TargetID, &v.Action, &v.Result, &v.Reason, &v.Source, &v.ChangeSummary, &v.VersionBefore, &v.VersionAfter, &v.BatchID, &v.OperationID, &v.ItemID, &v.Category); e != nil {
			return nil, 0, dbError(e)
		}
		if actor.ID != "" {
			actor.Kind = "SUBJECT_KIND_" + actor.Kind
			v.Actor = &actor
		}
		if subject.ID != "" {
			subject.Kind = "SUBJECT_KIND_" + subject.Kind
			v.Subject = &subject
		}
		result = append(result, v)
	}
	return result, n, dbError(rows.Err())
}
