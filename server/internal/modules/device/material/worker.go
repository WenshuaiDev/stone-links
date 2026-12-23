package material

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/binary"
	"errors"
	"fmt"
	"image/jpeg"
	"io"
	"os/exec"
	"strings"
	"time"

	in "stone-links/server/internal/modules/identity/port/inbound"
)

//go:embed worker.py
var converter string

type queued struct {
	id, mime, checksum string
	parts              int
	size               int64
	claimed            time.Time
}
type page struct {
	width, height int
	data          []byte
}

// The bridge binds this sink to the verified actor and prepare request.
// It is needed only until the original queue entry is claimed or expires.
type failureReport struct {
	ctx       context.Context
	operation string
	expires   *time.Timer
}

func (s *Service) takeReport(id string) *failureReport {
	value, ok := s.reports.LoadAndDelete(id)
	if !ok {
		return nil
	}
	report := value.(*failureReport)
	report.expires.Stop()
	return report
}

// Reserve no more than two slots across service replicas. A crashed process
// leaves a time-limited lease, not a permanently stuck task.
func (s *Service) claim(ctx context.Context) (queued, error) {
	var q queued
	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return q, err
	}
	defer tx.Rollback()
	var locked bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('material.queue',71204))`).Scan(&locked); err != nil || !locked {
		return q, err
	}
	err = tx.QueryRowContext(ctx, `UPDATE device_material_uploads SET claimed_at=clock_timestamp()
        WHERE id=(SELECT id FROM device_material_uploads WHERE state='CHECKING' AND expires_at>clock_timestamp()
        AND (claimed_at IS NULL OR claimed_at<clock_timestamp()-interval '125 seconds')
        AND (SELECT count(*) FROM device_material_uploads WHERE state='CHECKING' AND claimed_at>=clock_timestamp()-interval '125 seconds')<2
        ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
        RETURNING id,media_type,size_bytes,sha256,next_part-1,claimed_at`).
		Scan(&q.id, &q.mime, &q.size, &q.checksum, &q.parts, &q.claimed)
	if errors.Is(err, sql.ErrNoRows) {
		return queued{}, nil
	}
	if err != nil {
		return queued{}, err
	}
	return q, tx.Commit()
}
func (s *Service) worker(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-s.wake:
		}
		for ctx.Err() == nil {
			q, err := s.claim(ctx)
			if err != nil || q.id == "" {
				break
			}
			report := s.takeReport(q.id)
			run, cancel := context.WithTimeout(ctx, 120*time.Second)
			err = s.process(run, q)
			cancel()
			if err != nil && ctx.Err() == nil {
				reason := "CONTENT_REJECTED"
				if errors.Is(err, context.DeadlineExceeded) {
					reason = "TASK_EXPIRED"
				}
				result, failed := s.pool.ExecContext(ctx, `UPDATE device_material_uploads SET state='FAILED',reason_code=$3,checked_at=clock_timestamp()
                    WHERE id=$1 AND claimed_at=$2 AND state='CHECKING'`, q.id, q.claimed, reason)
				if failed == nil && report != nil {
					if n, _ := result.RowsAffected(); n == 1 {
						in.ReportTaskFailure(report.ctx, in.ModuleResult{TargetType: "device.upload", TargetID: q.id,
							OperationID: report.operation, Summary: "FAILED"})
					}
				}
			}
		}
	}
}

func (s *Service) process(ctx context.Context, q queued) error {
	rows, err := s.pool.QueryContext(ctx, `SELECT data FROM device_material_parts WHERE upload_id=$1 AND kind='ORIGINAL' ORDER BY part`, q.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	data := make([]byte, 0, q.size)
	count := 0
	for rows.Next() {
		var part []byte
		if err = rows.Scan(&part); err != nil {
			return err
		}
		if int64(len(data)+len(part)) > q.size {
			return invalid("size")
		}
		data = append(data, part...)
		count++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if count != q.parts || int64(len(data)) != q.size || digest(data) != q.checksum {
		return invalid("sha256")
	}
	pages, peak, err := render(ctx, q.mime, data)
	clear(data)
	if err != nil {
		return err
	}

	tx, err := s.pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id string
	if err = tx.QueryRowContext(ctx, `SELECT id FROM device_material_uploads WHERE id=$1 AND claimed_at=$2 AND state='CHECKING'
        AND expires_at>clock_timestamp() FOR UPDATE`, q.id, q.claimed).Scan(&id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO device_material_objects(upload_id,kind,page,size_bytes,parts,sha256) VALUES ($1,'ORIGINAL',0,$2,$3,$4)`, id, q.size, q.parts, q.checksum)
	if err != nil {
		return err
	}
	for i, p := range pages {
		_, err = tx.ExecContext(ctx, `INSERT INTO device_material_objects(upload_id,kind,page,size_bytes,parts,sha256,width,height)
            VALUES($1,'PREVIEW',$2,$3,$4,$5,$6,$7)`, id, i+1, len(p.data), (len(p.data)+partLimit-1)/partLimit, digest(p.data), p.width, p.height)
		if err != nil {
			return err
		}
		for offset := 0; offset < len(p.data); offset += partLimit {
			chunk := p.data[offset:min(offset+partLimit, len(p.data))]
			if _, err = tx.ExecContext(ctx, `INSERT INTO device_material_parts(upload_id,kind,page,part,data)
                VALUES ($1,'PREVIEW',$2,$3,$4)`, id, i+1, offset/partLimit+1, chunk); err != nil {
				return err
			}
		}
		clear(p.data)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE device_material_uploads SET state='READY',checked_at=clock_timestamp(),worker_peak_kib=$2 WHERE id=$1`, id, peak); err != nil {
		return err
	}
	return tx.Commit()
}

// There are no user-supplied filenames or paths on the command line. The
// child receives a clean environment and returns only bounded JPEG frames.
func render(ctx context.Context, mime string, data []byte) ([]page, uint32, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-B", "-c", converter, mime)
	cmd.Env = []string{"LANG=C.UTF-8"}
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	if err = cmd.Start(); err != nil {
		return nil, 0, err
	}
	pages, err := decodeFrames(out)
	var peak uint32
	if err == nil {
		err = binary.Read(out, binary.BigEndian, &peak)
	}
	if err != nil {
		_ = cmd.Process.Kill()
	}
	result := cmd.Wait()
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	if err != nil {
		return nil, 0, err
	}
	if result != nil {
		return nil, 0, result
	}
	if strings.HasPrefix(mime, "image/") && len(pages) != 1 || mime == "application/pdf" && len(pages) == 0 ||
		strings.HasPrefix(mime, "application/vnd.") && len(pages) != 0 {
		return nil, 0, invalid("mediaType")
	}
	return pages, peak, nil
}
func decodeFrames(r io.Reader) ([]page, error) {
	var pages []page
	remaining := 64 << 20
	for {
		var frame [3]uint32
		if err := binary.Read(r, binary.BigEndian, &frame); err != nil {
			return nil, err
		}
		if frame == [3]uint32{} {
			return pages, nil
		}
		w, h, n := int(frame[0]), int(frame[1]), int(frame[2])
		if len(pages) >= 300 || w < 1 || w > 2048 || h < 1 || h > 2048 || n < 1 || n > remaining {
			return nil, fmt.Errorf("preview exceeds limits")
		}
		remaining -= n
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return nil, err
		}
		config, err := jpeg.DecodeConfig(bytes.NewReader(buf))
		if err != nil || config.Width != w || config.Height != h {
			return nil, invalid("preview")
		}
		pages = append(pages, page{w, h, buf})
	}
}
