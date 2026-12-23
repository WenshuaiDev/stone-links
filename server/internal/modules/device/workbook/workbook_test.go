package workbook

import (
	"archive/zip"
	"bytes"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestTextRoundTrip(t *testing.T) {
	a := [8]string{"abc", "测试", "应变计", "MDL-00000001", "厂商", "_x000A_", "001", "=SUM(1,2)"}
	b, err := write(sheet{"设备", [][]string{columns, nil, a[:]}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := Read(b)
	if err != nil || len(rows) != 1 || rows[0].Number != 3 || rows[0].Cells != a {
		t.Fatal(err, rows)
	}
	f, err := Failures(rows)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Read(f)
	if err != nil || len(r) != 1 || r[0].Cells != a || r[0].Number != 2 {
		t.Fatal(err, r)
	}
	template, err := Template()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Read(template); err == nil {
		t.Fatal("template should be empty")
	}
	files, _ := unpack(template)
	if !bytes.Contains(files["xl/worksheets/sheet1.xml"], []byte("设备编码")) {
		t.Fatal("header")
	}
}
func TestBounds(t *testing.T) {
	rows := [][]string{columns}
	for i := 0; i < 1001; i++ {
		rows = append(rows, []string{"", "X", "Y"})
	}
	for _, sample := range [][][]string{rows, {{"设备名称"}}, {append(slices.Clone(columns), "额外列")}} {
		b, _ := write(sheet{"设备", sample})
		if _, err := Read(b); err == nil {
			t.Fatal("bad sheet")
		}
	}
	for _, b := range [][]byte{nil, make([]byte, (2<<20)+1)} {
		if _, err := Read(b); err == nil {
			t.Fatal("invalid archive")
		}
	}
}

func TestMalformedOrHiddenData(t *testing.T) {
	valid := sheet{"设备", [][]string{columns, {"", "甲", "应变计"}}}
	for _, extra := range []sheet{{"说明", instructions}, {"说明", [][]string{{"业务记录"}}}, {"错误说明", [][]string{{"额外资料"}}}, {"设备", valid.rows}} {
		data, err := write(valid, extra)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Read(data)
		if (err == nil) != (len(extra.rows) == len(instructions)) {
			t.Fatalf("notes %s %v", extra.title, err)
		}
	}
	b, _ := write(valid)
	for _, fragment := range []string{"hidden", "merge", "dangling", "expanded", "root", "rowlimit"} {
		t.Run(fragment, func(t *testing.T) {
			f, _ := unpack(b)
			const key = "xl/worksheets/sheet1.xml"
			switch fragment {
			case "hidden":
				f[key] = bytes.Replace(f[key], []byte(`<row r="2"`), []byte(`<row hidden="1" r="2"`), 1)
			case "merge":
				f[key] = bytes.Replace(f[key], []byte("</worksheet>"), []byte("<mergeCell/></worksheet>"), 1)
			case "dangling":
				f["xl/worksheets/sheet3.xml"] = f[key]
			case "expanded":
				f["large.xml"] = make([]byte, 16<<20)
			case "root":
				f["_rels/.rels"] = []byte("<Relationships/>")
			case "rowlimit":
				f[key] = bytes.ReplaceAll(f[key], []byte(`2"`), []byte(`10002"`))
			}
			var out bytes.Buffer
			z := zip.NewWriter(&out)
			for name, data := range f {
				w, _ := z.Create(name)
				if _, err := w.Write(data); err != nil {
					t.Fatal(err)
				}
			}
			if err := z.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := Read(out.Bytes()); err == nil {
				t.Fatal(fragment)
			}
		})
	}
}
func TestFileSizeLimit(t *testing.T) {
	// Valid field lengths can still produce an oversized compressed result.
	rng := rand.New(rand.NewSource(17))
	rows := [][]string{columns}
	for i := 0; i < 10000; i++ {
		cells := []string{"D"}
		for _, n := range []int{100, 64, 128, 100, 128, 3, 32, 500} {
			var text strings.Builder
			for j := 0; j < n; j++ {
				text.WriteRune(rune(0x4e00 + rng.Intn(20000)))
			}
			cells = append(cells, text.String())
		}
		rows = append(rows, cells)
	}
	if data, err := Export(rows); data != nil || err == nil || !strings.Contains(err.Error(), "16 MiB") {
		t.Fatal("E08 oversized output was not refused", len(data), err)
	}
}
