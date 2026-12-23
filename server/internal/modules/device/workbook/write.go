// Package workbook handles a deliberately narrow subset of SpreadsheetML.
// All output uses inline text cells, including errors and formula-like strings.
package workbook

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

const MediaType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
const sheetNS = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
const relNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
const packageNS = "http://schemas.openxmlformats.org/package/2006/relationships"
const declaration = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`

var columns = []string{"设备编码", "设备名称", "设备类型路径", "型号编码", "设备厂商", "厂商型号", "出厂序列号", "备注"}
var escaped = regexp.MustCompile(`_x[0-9A-Fa-f]{4}_`)

type Row struct {
	Number         int32
	Cells          [8]string
	Field, Problem string
}
type sheet struct {
	title string
	rows  [][]string
}

var instructions = [][]string{
	{"设备名称必填。填写型号编码、设备厂商和厂商型号组合或完整设备类型路径。每台设备一行，全部使用文本格式。"},
	{"编码留空将在确认时分配。请保留序列号前导零，勿使用数字、日期或公式。"},
	{"一次最多 1,000 行，文件最大 2 MiB。没有编码及完整厂商和序列号的设备重复上传可能重复建档。"},
	columns, {"YB-001", "1 号应变计", "", "MDL-00000001", "", "", "000012", "按型号编码登记"},
	{"CJ-001", "1 号采集器", "", "", "示例厂商", "A1", "000013", "按厂商和厂商型号登记"},
	{"BY-001", "备用传感器", "传感器/应变传感器", "", "", "", "000014", "直接登记类型"},
}
var failureHead = []string{"新行号", "原行号", "字段", "错误", "处理建议"}

func Template() ([]byte, error) {
	return write(sheet{"设备", [][]string{columns}}, sheet{"说明", instructions})
}
func Failures(rows []Row) ([]byte, error) {
	data := sheet{"设备", [][]string{columns}}
	tips := sheet{"错误说明", [][]string{failureHead}}
	for i := range rows {
		r := &rows[i]
		data.rows = append(data.rows, r.Cells[:])
		tips.rows = append(tips.rows, []string{strconv.Itoa(i + 2), strconv.Itoa(int(r.Number)), r.Field, r.Problem, "请修正设备页对应列，重新上传并预检"})
	}
	return write(data, tips)
}
func Export(rows [][]string) ([]byte, error) { return write(sheet{"设备", rows}) }

func write(sheets ...sheet) ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	put := func(path, body string) error {
		f, err := z.Create(path)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, declaration+body)
		return err
	}
	if err := put("_rels/.rels", `<Relationships xmlns="`+packageNS+`"><Relationship Id="rId1" Type="`+relNS+`/officeDocument" Target="xl/workbook.xml"/></Relationships>`); err != nil {
		return nil, err
	}
	if err := put("xl/styles.xml", `<styleSheet xmlns="`+sheetNS+`"><fonts count="1"><font><sz val="11"/><name val="Calibri"/></font></fonts><fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills><borders count="1"><border/></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="49" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`); err != nil {
		return nil, err
	}
	types := `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`
	book := `<workbook xmlns="` + sheetNS + `" xmlns:r="` + relNS + `"><sheets>`
	rel := `<Relationships xmlns="` + packageNS + `"><Relationship Id="styles" Type="` + relNS + `/styles" Target="styles.xml"/>`
	for i, s := range sheets {
		n := strconv.Itoa(i + 1)
		path := "worksheets/sheet" + n + ".xml"
		types += `<Override PartName="/xl/` + path + `" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`
		book += `<sheet name="` + s.title + `" sheetId="` + n + `" r:id="rId` + n + `"/>`
		rel += `<Relationship Id="rId` + n + `" Type="` + relNS + `/worksheet" Target="` + path + `"/>`
		f, err := z.Create("xl/" + path)
		if err != nil {
			return nil, err
		}
		if err = writeSheet(f, s.rows); err != nil {
			return nil, err
		}
	}
	if err := put("[Content_Types].xml", types+"</Types>"); err != nil {
		return nil, err
	}
	if err := put("xl/workbook.xml", book+"</sheets></workbook>"); err != nil {
		return nil, err
	}
	if err := put("xl/_rels/workbook.xml.rels", rel+"</Relationships>"); err != nil {
		return nil, err
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	if b.Len() > 16<<20 {
		return nil, errors.New("file exceeds 16 MiB")
	}
	return b.Bytes(), nil
}
func writeSheet(w io.Writer, rows [][]string) error {
	_, err := fmt.Fprintf(w, `%s<worksheet xmlns="%s"><cols><col min="1" max="%d" width="26" customWidth="1" style="1"/></cols><sheetData>`, declaration, sheetNS, len(rows[0]))
	if err != nil {
		return err
	}
	var row bytes.Buffer
	for i, cells := range rows {
		row.Reset()
		fmt.Fprintf(&row, `<row r="%d">`, i+1)
		for j, v := range cells {
			if utf8.RuneCountInString(v) > 32767 {
				return errors.New("cell too long")
			}
			fmt.Fprintf(&row, `<c r="%c%d" s="1" t="inlineStr"><is><t xml:space="preserve">`, 'A'+j, i+1)
			if strings.Contains(v, "_x") {
				v = escaped.ReplaceAllStringFunc(v, func(s string) string { return "_x005F_" + s[1:] })
			}
			if err := xml.EscapeText(&row, []byte(v)); err != nil {
				return err
			}
			row.WriteString("</t></is></c>")
		}
		row.WriteString("</row>")
		if _, err = w.Write(row.Bytes()); err != nil {
			return err
		}
	}
	_, err = io.WriteString(w, "</sheetData></worksheet>")
	return err
}
