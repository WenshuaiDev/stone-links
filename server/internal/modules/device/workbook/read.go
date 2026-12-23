package workbook

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var invalid = errors.New("工作簿结构错误，请使用原始模板，检查工作表、表头和行数")
var unsafe = errors.New("仅支持未加密的纯文本 xlsx，不得使用宏、外部链接、隐藏或合并数据")

type relation struct {
	ID     string `xml:"Id,attr"`
	Target string `xml:"Target,attr"`
	Type   string `xml:"Type,attr"`
	Mode   string `xml:"TargetMode,attr"`
}
type relations struct {
	Items []relation `xml:"Relationship"`
}
type richText struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (rt richText) value() string {
	var b strings.Builder
	b.WriteString(rt.Text)
	for _, r := range rt.Runs {
		b.WriteString(r.Text)
	}
	return escaped.ReplaceAllStringFunc(b.String(), func(s string) string {
		n, _ := strconv.ParseUint(s[2:6], 16, 16)
		return string(rune(n))
	})
}

type tab struct {
	Name  string `xml:"name,attr"`
	State string `xml:"state,attr"`
	ID    string `xml:"id,attr"`
}

func unpack(data []byte) (map[string][]byte, error) {
	if len(data) > 2<<20 {
		return nil, errors.New("压缩文件不能超过 2 MiB")
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) > 512 {
		return nil, invalid
	}
	files := map[string][]byte{}
	left := int64(16 << 20)
	for _, f := range reader.File {
		if f.FileInfo().IsDir() && f.UncompressedSize64 == 0 {
			continue
		}
		k := strings.ToLower(f.Name)
		if f.Flags&1 != 0 || path.Clean(k) != k || strings.ContainsAny(k, "\\:") || strings.HasPrefix(k, "/") || strings.HasPrefix(k, "..") || files[k] != nil || strings.Contains(k, "externallink") || strings.Contains(k, "vbaproject") || strings.HasSuffix(k, ".bin") || strings.Contains(k, "macrosheet") || strings.Contains(k, "connections.xml") || strings.Contains(k, "embeddings/") {
			return nil, unsafe
		}
		if f.UncompressedSize64 > uint64(left) {
			return nil, invalid
		}
		r, e := f.Open()
		if e != nil {
			return nil, invalid
		}
		buf, e := io.ReadAll(io.LimitReader(r, left+1))
		r.Close()
		left -= int64(len(buf))
		if e != nil || left < 0 {
			return nil, invalid
		}
		if strings.HasSuffix(k, ".rels") {
			var refs relations
			if xml.Unmarshal(buf, &refs) != nil {
				return nil, invalid
			}
			for _, ref := range refs.Items {
				if strings.EqualFold(ref.Mode, "external") || strings.Contains(ref.Target, ":") || strings.HasPrefix(ref.Target, "//") || strings.Contains(strings.ToLower(ref.Type), "externallink") {
					return nil, unsafe
				}
			}
		}
		files[k] = buf
	}
	return files, nil
}
func Read(data []byte) ([]Row, error) {
	files, err := unpack(data)
	if err != nil {
		return nil, err
	}
	types := strings.ToLower(string(files["[content_types].xml"]))
	if strings.Contains(types, "macroenabled") || !strings.Contains(types, "spreadsheetml.sheet.main+xml") || files["_rels/.rels"] == nil {
		return nil, invalid
	}
	var root relations
	if xml.Unmarshal(files["_rels/.rels"], &root) != nil {
		return nil, invalid
	}
	office := 0
	for _, r := range root.Items {
		if r.Type == relNS+"/officeDocument" {
			if strings.TrimPrefix(r.Target, "/") != "xl/workbook.xml" {
				return nil, invalid
			}
			office++
		}
	}
	if office != 1 {
		return nil, invalid
	}
	var content struct {
		XMLName xml.Name `xml:"Types"`
	}
	if xml.Unmarshal(files["[content_types].xml"], &content) != nil {
		return nil, invalid
	}
	var book struct {
		XMLName  xml.Name   `xml:"workbook"`
		Sheets   []tab      `xml:"sheets>sheet"`
		External []struct{} `xml:"externalReferences>externalReference"`
	}
	if xml.Unmarshal(files["xl/workbook.xml"], &book) != nil || len(book.Sheets) < 1 || len(book.Sheets) > 2 || len(book.External) > 0 {
		return nil, invalid
	}
	var refs relations
	if xml.Unmarshal(files["xl/_rels/workbook.xml.rels"], &refs) != nil {
		return nil, invalid
	}
	targets := map[string]string{}
	for _, r := range refs.Items {
		if strings.HasSuffix(r.Type, "/worksheet") {
			if targets[r.ID] != "" || r.ID == "" {
				return nil, invalid
			}
			dest := strings.ToLower(r.Target)
			if !strings.HasPrefix(dest, "/") {
				dest = "xl/" + dest
			}
			dest = strings.TrimPrefix(path.Clean(dest), "/")
			if !strings.HasPrefix(dest, "xl/worksheets/") || files[dest] == nil {
				return nil, invalid
			}
			targets[r.ID] = dest
		}
	}
	if len(targets) != len(book.Sheets) {
		return nil, invalid
	}
	seen := map[string]bool{}
	for i, t := range book.Sheets {
		if t.State != "" && t.State != "visible" || i == 0 && t.Name != "设备" || i == 1 && t.Name != "说明" && t.Name != "错误说明" || targets[t.ID] == "" || seen[targets[t.ID]] {
			return nil, unsafe
		}
		seen[targets[t.ID]] = true
	}
	for k := range files {
		if strings.HasPrefix(k, "xl/worksheets/") && strings.HasSuffix(k, ".xml") && !seen[k] {
			return nil, invalid
		}
	}
	var table struct {
		Items []richText `xml:"si"`
	}
	if raw, ok := files["xl/sharedstrings.xml"]; ok && xml.Unmarshal(raw, &table) != nil {
		return nil, invalid
	}
	stringsTable := make([]string, len(table.Items))
	for i, r := range table.Items {
		stringsTable[i] = r.value()
	}
	if len(book.Sheets) == 2 {
		t := book.Sheets[1]
		if _, err := scan(files[targets[t.ID]], stringsTable, t.Name); err != nil {
			return nil, err
		}
	}
	return scan(files[targets[book.Sheets[0].ID]], stringsTable, "设备")
}

type cell struct {
	Ref     string   `xml:"r,attr"`
	Kind    string   `xml:"t,attr"`
	Value   string   `xml:"v"`
	Text    richText `xml:"is"`
	Formula *string  `xml:"f"`
}

func (c cell) value(table []string) (string, string) {
	if c.Formula != nil {
		return "=" + *c.Formula, "不支持公式，请改用文本"
	}
	switch c.Kind {
	case "inlineStr":
		return c.Text.value(), ""
	case "s":
		i, e := strconv.Atoi(c.Value)
		if e == nil && i >= 0 && i < len(table) {
			return table[i], ""
		}
		return c.Value, "文本索引错误"
	case "str":
		return c.Value, ""
	}
	if c.Value == "" {
		return "", ""
	}
	return c.Value, "请使用文本单元格"
}

var refPattern = regexp.MustCompile(`^([A-H])([1-9][0-9]{0,4})$`)
var fields = []string{"deviceCode", "name", "typePath", "modelCode", "manufacturer", "vendorModel", "serialNumber", "remark"}

func scan(data []byte, table []string, title string) ([]Row, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var rows []Row
	var line int
	var row *Row
	col := 0
	header := false
	var stack []string
	sheet, body := false, false
	remaining := 16 << 20
	for {
		tok, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, invalid
		}
		switch el := tok.(type) {
		case xml.StartElement:
			parent := ""
			if len(stack) > 0 {
				parent = stack[len(stack)-1]
			} else if el.Name.Local != "worksheet" {
				return nil, invalid
			}
			if el.Name.Local != "c" {
				stack = append(stack, el.Name.Local)
			}
			switch el.Name.Local {
			case "worksheet":
				if sheet || el.Name.Space != sheetNS {
					return nil, invalid
				}
				sheet = true
			case "sheetData":
				if parent != "worksheet" || body {
					return nil, invalid
				}
				body = true
			case "mergeCell", "hyperlink", "oleObject":
				return nil, unsafe
			case "row", "col":
				num := line + 1
				for _, a := range el.Attr {
					if a.Name.Local == "hidden" && (a.Value == "1" || a.Value == "true") {
						return nil, unsafe
					}
					if a.Name.Local == "r" {
						num, err = strconv.Atoi(a.Value)
						if err != nil {
							return nil, invalid
						}
					}
				}
				if el.Name.Local == "col" {
					continue
				}
				if parent != "sheetData" || num <= line || num > 10001 || row != nil {
					return nil, invalid
				}
				line = num
				row = &Row{Number: int32(line)}
				col = 0
			case "c":
				if parent != "row" || row == nil {
					return nil, invalid
				}
				var c cell
				if decoder.DecodeElement(&c, &el) != nil {
					return nil, invalid
				}
				if c.Ref != "" {
					match := refPattern.FindStringSubmatch(c.Ref)
					if len(match) == 0 || match[2] != strconv.Itoa(line) || int(match[1][0]-'A') < col {
						return nil, invalid
					}
					col = int(match[1][0] - 'A')
				}
				if col >= len(fields) {
					return nil, invalid
				}
				v, issue := c.value(table)
				remaining -= len(v)
				if remaining < 0 {
					return nil, invalid
				}
				row.Cells[col] = v
				if issue != "" && row.Problem == "" {
					row.Field, row.Problem = fields[col], issue
				}
				col++
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
			if el.Name.Local == "row" {
				if row == nil {
					return nil, invalid
				}
				if title != "设备" {
					// Only the issued explanatory content and error report are non-data sheets.
					if row.Problem != "" {
						return nil, invalid
					}
					var expected [8]string
					if title == "说明" {
						if line > len(instructions) {
							return nil, invalid
						}
						copy(expected[:], instructions[line-1])
					} else if line == 1 {
						copy(expected[:], failureHead)
					} else {
						original, err := strconv.Atoi(row.Cells[1])
						if line > 1001 || err != nil || original < 2 || original > 10001 || row.Cells[0] != strconv.Itoa(line) || row.Cells[4] != "请修正设备页对应列，重新上传并预检" || row.Cells[5] != "" || row.Cells[6] != "" || row.Cells[7] != "" {
							return nil, invalid
						}
						expected = row.Cells
					}
					if row.Cells != expected {
						return nil, invalid
					}
				} else if line == 1 {
					if row.Problem != "" || !slices.Equal(row.Cells[:], columns) {
						return nil, invalid
					}
					header = true
				} else if row.Problem != "" || slices.ContainsFunc(row.Cells[:], func(s string) bool { return strings.TrimSpace(s) != "" }) {
					rows = append(rows, *row)
					if len(rows) > 1000 {
						return nil, invalid
					}
				}
				row = nil
			}
		}
	}
	if !sheet || !body || len(stack) != 0 {
		return nil, invalid
	}
	if title != "设备" {
		if (title == "说明" && line != len(instructions)) || line < 1 {
			return nil, invalid
		}
		return nil, nil
	}
	if !header || len(rows) == 0 {
		return nil, invalid
	}
	return rows, nil
}
