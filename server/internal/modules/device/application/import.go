package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"

	pb "stone-links/server/gen/device/v1"
	a "stone-links/server/internal/access"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
	d "stone-links/server/internal/modules/device/domain"
	"stone-links/server/internal/modules/device/workbook"
	in "stone-links/server/internal/modules/identity/port/inbound"
)

func book(name string, data []byte) *pb.Workbook {
	return &pb.Workbook{FileName: name, MediaType: workbook.MediaType, ContentBase64: base64.StdEncoding.EncodeToString(data)}
}
func (s *Service) GetImportTemplate(context.Context, in.View, in.Plan, proto.Message) (proto.Message, error) {
	data, err := workbook.Template()
	if err != nil {
		return nil, err
	}
	return &pb.GetImportTemplateResponse{Workbook: book("设备导入模板.xlsx", data)}, nil
}
func fileProfile(r *workbook.Row) d.Profile {
	return d.Profile{Code: r.Cells[0], Name: r.Cells[1], Manufacturer: r.Cells[4], SerialNumber: r.Cells[6], Remark: r.Cells[7]}
}
func resolveRow(db pg.Store, row *workbook.Row, cache map[[4]string]pg.Option) (pg.Option, error) {
	path, err := pathQuery(strings.TrimSpace(row.Cells[2]))
	if err != nil {
		return pg.Option{}, invalid("typePath")
	}
	code, ok := d.Text(row.Cells[3], false, 64)
	if !ok {
		return pg.Option{}, invalid("modelCode")
	}
	maker, ok := d.Text(row.Cells[4], false, 128)
	if !ok {
		return pg.Option{}, invalid("manufacturer")
	}
	vendor, ok := d.Text(row.Cells[5], false, 100)
	if !ok {
		return pg.Option{}, invalid("vendorModel")
	}
	if code == "" && vendor != "" && maker == "" {
		return pg.Option{}, invalid("manufacturer")
	}
	if code == "" && vendor == "" && path == "" {
		return pg.Option{}, invalid("typePath")
	}
	key := [4]string{path, code, maker, vendor}
	if val, ok := cache[key]; ok {
		return val, nil
	}
	val, err := db.ResolveFile(path, code, maker, vendor)
	if err == nil && cache != nil {
		cache[key] = val
	}
	return val, err
}

func preflight(db pg.Store, rows []workbook.Row) (*batch, *pb.Counts, error) {
	b := &batch{ID: uuid.NewString(), Kind: "IMPORT", Reserved: map[string]bool{}}
	counts := &pb.Counts{}
	codes := map[string]int{}
	pairs := map[string]int{}
	cache := map[[4]string]pg.Option{}
	var uniqueCodes []string
	var profiles []d.Profile
	for i := range rows {
		row := &rows[i]
		it := item{ID: uuid.NewString(), Position: int32(i + 1), FileRow: row, Profile: fileProfile(row), Result: ready}
		bad := it.Profile.Normalize()
		if row.Problem != "" {
			bad = row.Field
		}
		if bad != "" {
			it.Result = failed
			it.Field = bad
			it.Reason = "INVALID_ARGUMENT"
		}
		if code := it.Profile.Code; code != "" && !strings.ContainsRune(code, 0) {
			codes[code]++
			if codes[code] == 1 {
				uniqueCodes = append(uniqueCodes, code)
			}
		}
		if it.Result == ready {
			o, err := resolveRow(db, row, cache)
			if err != nil {
				var issue *in.Error
				if !errors.As(err, &issue) {
					return nil, nil, err
				}
				it.Result, it.Field, it.Reason = failed, issue.Field, issue.Reason
				if issue.DetailCode != "" {
					it.Reason = issue.DetailCode
				}
			} else {
				mergeCatalog(&it.Profile, o)
			}
		}
		if k := it.Profile.DuplicateKey(); it.Result == ready && k != "" && !strings.ContainsRune(k, 0) {
			pairs[k]++
			profiles = append(profiles, it.Profile)
		}
		b.Items = append(b.Items, it)
	}
	occupied, err := db.Occupied(uniqueCodes, "")
	if err != nil {
		return nil, nil, err
	}
	existing, err := db.Duplicates(profiles, "", "")
	if err != nil {
		return nil, nil, err
	}
	for i := range b.Items {
		x := &b.Items[i]
		code, key := x.Profile.Code, x.Profile.DuplicateKey()
		x.Matches = fingerprint(existing[key])
		switch {
		case codes[code] > 1:
			x.Result = failed
			x.Reason = "FILE_CODE_DUPLICATE"
			x.Field = "deviceCode"
		case occupied[code]:
			x.Result = failed
			x.Reason = "CODE_TAKEN"
			x.Field = "deviceCode"
		case x.Result == ready && (pairs[key] > 1 || len(existing[key]) > 0):
			x.Result = duplicate
			x.Reason = "DUPLICATE_CONFIRM_REQUIRED"
			x.Field = "serialNumber"
		}
		if code != "" && x.Result != failed {
			b.Reserved[code] = true
		}
		sum(counts, x.Result)
	}
	return b, counts, nil
}

func importRows(db pg.Store, p in.Plan, b *batch, problem string, page page) ([]*pb.ItemResult, int64, error) {
	var rows []*pb.ItemResult
	var total int64
	var profiles []d.Profile
	index := map[int32]item{}
	related := map[string][]int32{}
	for _, x := range b.Items {
		if k := x.Profile.DuplicateKey(); k != "" {
			related[k] = append(related[k], x.FileRow.Number)
		}
		if problem != "" && x.Result != problem {
			continue
		}
		total++
		if total <= int64(page.offset()) || len(rows) >= int(page.size) {
			continue
		}
		r := present(x)

		rows = append(rows, r)
		if x.Result == duplicate {
			profiles = append(profiles, x.Profile)
			index[x.Position] = x
		}
	}
	matches, err := db.Duplicates(profiles, "", "")
	if err != nil {
		return nil, 0, err
	}
	var all []pg.Match
	for _, group := range matches {
		all = append(all, group...)
	}
	labels, err := visibleMatches(db, p, all)
	if err != nil {
		return nil, 0, err
	}
	for _, r := range rows {
		if r.Result != duplicate {
			continue
		}
		x := index[r.Position]
		k := x.Profile.DuplicateKey()
		if fingerprint(matches[k]) != x.Matches {
			return nil, 0, stale()
		}
		r.Matches = labels[k]
		for _, n := range related[k] {
			if n != r.GetRowNumber() {
				r.MatchingRows = append(r.MatchingRows, n)
			}
		}
	}
	return rows, total, nil
}
func (s *Service) PreviewImport(ctx context.Context, _ in.View, _ in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.PreviewImportRequest)
	if len(req.FileName) <= 5 || !strings.HasSuffix(strings.ToLower(req.FileName), ".xlsx") || strings.ContainsAny(req.FileName, "/\\") {
		return nil, invalid("fileName")
	}
	data, err := base64.StdEncoding.Strict().DecodeString(req.ContentBase64)
	if err != nil {
		return nil, invalid("contentBase64")
	}
	if len(data) > 2<<20 {
		return nil, fail("PAYLOAD_TOO_LARGE")
	}
	rows, err := workbook.Read(data)
	if err != nil {
		return nil, invalid("contentBase64")
	}
	// The bridge has already checked P09. Parsing uses no authorization
	// transaction. Acquire a fresh read view to evaluate the resulting rows.
	var out *pb.BatchPreview
	err = in.RunModule(ctx, false, func(v in.View, p in.Plan) error {
		var err error
		out, err = s.previewRows(ctx, pg.From(ctx, v), p, rows)
		return err
	})
	return &pb.PreviewImportResponse{Preview: out}, err
}

func (s *Service) previewRows(ctx context.Context, db pg.Store, p in.Plan, rows []workbook.Row) (*pb.BatchPreview, error) {
	b, counts, err := preflight(db, rows)
	if err != nil {
		return nil, err
	}
	out := &pb.BatchPreview{BatchId: b.ID, Counts: counts, Summary: "仅登记有效行及已确认的疑似重复行，成功后均待启用且未分组。",
		Warnings: []string{"没有编码及完整厂商和序列号时，重新上传可能重复建档。"}}
	out.Items, _, err = importRows(db, p, b, "", page{1, 20})
	if err != nil {
		return nil, err
	}
	out.PreviewToken, out.ExpiresAt, err = s.save(ctx, p, &preview{Batch: b})
	return out, err
}
func (s *Service) ListImportRows(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	req := m.(*pb.ListImportRowsRequest)
	pgno, err := pagination(req)
	if err != nil {
		return nil, err
	}
	if !valid(req.BatchId) {
		return nil, invalid("batchId")
	}
	if !slices.Contains([]string{"", ready, duplicate, failed}, req.GetProblem()) {
		return nil, invalid("problem")
	}
	token, err := s.cache.Get(ctx, "device:rows:"+req.BatchId).Result()
	if errors.Is(err, redis.Nil) {
		return nil, stale()
	}
	if err != nil {
		return nil, fail("DEPENDENCY_UNAVAILABLE")
	}
	x, err := s.load(ctx, p, token)
	if err != nil {
		return nil, err
	}
	if x.Batch == nil || x.Batch.ID != req.BatchId {
		return nil, stale()
	}
	rows, total, err := importRows(pg.From(ctx, v), p, x.Batch, req.GetProblem(), pgno)
	return &pb.ListImportRowsResponse{Items: rows, Total: total, Page: pgno.number, PageSize: pgno.size}, err
}

func (s *Service) GetImportFailures(ctx context.Context, v in.View, p in.Plan, m proto.Message) (proto.Message, error) {
	id := m.(*pb.GetImportFailuresRequest).BatchId
	if !valid(id) {
		return nil, invalid("batchId")
	}
	db := pg.From(ctx, v)
	if _, err := db.Batch(p.Subject.ID, id, a.DeviceImport, "", false); err != nil {
		return nil, err
	}
	items, err := db.Items(id, failed, 1000, 0, true)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, invalid("batchId")
	}
	var rows []workbook.Row
	for _, failedItem := range items {
		if len(failedItem.Payload) == 0 {
			return nil, conflict("TASK_EXPIRED", "batchId")
		}
		var x item
		if err = json.Unmarshal(failedItem.Payload, &x); err != nil {
			return nil, err
		}
		if x.FileRow == nil {
			return nil, fail("INTERNAL")
		}
		row := *x.FileRow
		row.Field = failedItem.Field
		if row.Problem == "" || failedItem.Reason != "INVALID_ARGUMENT" {
			row.Problem = advice[failedItem.Reason]
		}
		rows = append(rows, row)
	}
	data, err := workbook.Failures(rows)
	if err != nil {
		return nil, err
	}
	return &pb.GetImportFailuresResponse{Workbook: book("设备导入失败-"+id[:8]+".xlsx", data)}, nil
}
