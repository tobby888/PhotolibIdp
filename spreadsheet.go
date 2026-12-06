package main

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/extrame/xls"
	"github.com/xuri/excelize/v2"
)

// Limits for the student-ID roster import. A department roster is hundreds of rows; the
// caps keep a mistaken upload (a whole-school export, a zip bomb disguised as .xlsx) from
// tying up the single-process IdP.
const (
	maxImportFileBytes = 10 << 20
	maxImportDataRows  = 5000
	maxImportColumns   = 200
)

var (
	xlsxMagic = []byte("PK\x03\x04")
	xlsMagic  = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}

	errUnsupportedSpreadsheet = errors.New("只支持 Excel 文件（.xlsx 或 .xls）")
)

// workbook is a parsed spreadsheet: the sheet names and the cell text of one sheet.
type workbook struct {
	Sheets []string
	Sheet  string
	Rows   [][]string
}

// readWorkbook parses an .xlsx or .xls file (detected by content, not by file name) and
// returns the requested sheet, or the first sheet when sheet is empty.
func readWorkbook(data []byte, sheet string) (workbook, error) {
	switch {
	case bytes.HasPrefix(data, xlsxMagic):
		return readXLSX(data, sheet)
	case bytes.HasPrefix(data, xlsMagic):
		return readXLS(data, sheet)
	default:
		return workbook{}, errUnsupportedSpreadsheet
	}
}

func readXLSX(data []byte, sheet string) (workbook, error) {
	file, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{
		// Unzipped-size caps guard against decompression bombs.
		UnzipSizeLimit:    256 << 20,
		UnzipXMLSizeLimit: 64 << 20,
	})
	if err != nil {
		return workbook{}, errors.New("无法读取该 .xlsx 文件，请确认它是有效的 Excel 工作簿")
	}
	defer file.Close()
	book := workbook{Sheets: file.GetSheetList()}
	name, err := pickSheet(book.Sheets, sheet)
	if err != nil {
		return workbook{}, err
	}
	book.Sheet = name
	// Raw values: a student ID typed as a number must come back as its digits, not as the
	// cell's display format (e.g. "2.02E+09" or "2,023,001,234").
	rows, err := file.GetRows(name, excelize.Options{RawCellValue: true})
	if err != nil {
		return workbook{}, errors.New("无法读取工作表「" + name + "」")
	}
	book.Rows = rows
	return book, nil
}

func readXLS(data []byte, sheet string) (book workbook, err error) {
	// The BIFF reader panics on some malformed files and on absent rows; a bad upload must
	// become a validation error, never take the server down.
	defer func() {
		if recovered := recover(); recovered != nil {
			book, err = workbook{}, errors.New("无法读取该 .xls 文件，请确认它是有效的 Excel 97-2003 工作簿，或另存为 .xlsx 后重试")
		}
	}()
	file, openErr := xls.OpenReader(bytes.NewReader(data), "utf-8")
	if openErr != nil || file == nil {
		return workbook{}, errors.New("无法读取该 .xls 文件，请确认它是有效的 Excel 97-2003 工作簿")
	}
	for i := 0; i < file.NumSheets(); i++ {
		book.Sheets = append(book.Sheets, file.GetSheet(i).Name)
	}
	name, err := pickSheet(book.Sheets, sheet)
	if err != nil {
		return workbook{}, err
	}
	book.Sheet = name
	var target *xls.WorkSheet
	for i := 0; i < file.NumSheets(); i++ {
		if s := file.GetSheet(i); s.Name == name {
			target = s
			break
		}
	}
	for r := 0; r <= int(target.MaxRow); r++ {
		row := xlsRow(target, r)
		if row == nil {
			book.Rows = append(book.Rows, nil)
			continue
		}
		last := min(row.LastCol(), maxImportColumns)
		cells := make([]string, 0, last)
		for c := 0; c < last; c++ {
			cells = append(cells, row.Col(c))
		}
		book.Rows = append(book.Rows, cells)
	}
	return book, nil
}

// xlsRow returns nil for a row the sheet does not contain (the library panics on those).
func xlsRow(sheet *xls.WorkSheet, index int) (row *xls.Row) {
	defer func() {
		if recover() != nil {
			row = nil
		}
	}()
	return sheet.Row(index)
}

func pickSheet(sheets []string, requested string) (string, error) {
	if len(sheets) == 0 {
		return "", errors.New("工作簿里没有工作表")
	}
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return sheets[0], nil
	}
	for _, name := range sheets {
		if name == requested {
			return name, nil
		}
	}
	return "", errors.New("工作簿里没有名为「" + requested + "」的工作表")
}

var spreadsheetNumber = regexp.MustCompile(`^[+-]?\d+(\.\d+)?([eE][+-]?\d+)?$`)

// cleanCell trims a cell and turns spreadsheet renderings of whole numbers back into plain
// digits: "2023001234.0", "2.023001234E9" and "2.023001234e+09" all become "2023001234".
// Student IDs are routinely stored as numbers in rosters; without this they would fail
// validation or, worse, be recorded in scientific notation.
func cleanCell(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\u00a0", " "))
	if !spreadsheetNumber.MatchString(value) || !strings.ContainsAny(value, ".eE") {
		return value
	}
	number, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsInf(number, 0) || number != math.Trunc(number) || math.Abs(number) >= 1e15 {
		return value
	}
	return strconv.FormatInt(int64(number), 10)
}

// columnName is the spreadsheet letter of a zero-based column index: 0 → A, 26 → AA.
func columnName(index int) string {
	name := ""
	for index >= 0 {
		name = string(rune('A'+index%26)) + name
		index = index/26 - 1
	}
	return name
}

type importHeader struct {
	Index  int    `json:"index"`
	Column string `json:"column"`
	Label  string `json:"label"`
}

type importRawRow struct {
	RowNumber int      `json:"rowNumber"`
	Cells     []string `json:"cells"`
}

// importTable is a sheet split into its header row and data rows. The header row is the
// first row with any non-blank cell (rosters often start with a title row left blank or a
// few empty rows); everything below it that is not entirely blank is data.
type importTable struct {
	HeaderRow int            `json:"headerRow"`
	Headers   []importHeader `json:"headers"`
	Rows      []importRawRow `json:"rows"`
	Truncated bool           `json:"truncated"`
}

func extractImportTable(rows [][]string) (importTable, error) {
	headerIndex := -1
	for i, row := range rows {
		if !blankRow(row) {
			headerIndex = i
			break
		}
	}
	if headerIndex < 0 {
		return importTable{}, errors.New("工作表是空的，没有找到表头")
	}
	width := 0
	for _, row := range rows[headerIndex:] {
		width = max(width, lastNonBlank(row)+1)
	}
	if width > maxImportColumns {
		return importTable{}, fmt.Errorf("工作表的列数超过 %d 列，请只保留需要导入的列", maxImportColumns)
	}
	table := importTable{HeaderRow: headerIndex + 1}
	header := rows[headerIndex]
	for c := 0; c < width; c++ {
		label := ""
		if c < len(header) {
			label = cleanCell(header[c])
		}
		if label == "" {
			label = "（未命名列 " + columnName(c) + "）"
		}
		table.Headers = append(table.Headers, importHeader{Index: c, Column: columnName(c), Label: label})
	}
	for i := headerIndex + 1; i < len(rows); i++ {
		if blankRow(rows[i]) {
			continue
		}
		if len(table.Rows) == maxImportDataRows {
			table.Truncated = true
			break
		}
		cells := make([]string, width)
		for c := 0; c < width && c < len(rows[i]); c++ {
			cells[c] = cleanCell(rows[i][c])
		}
		table.Rows = append(table.Rows, importRawRow{RowNumber: i + 1, Cells: cells})
	}
	return table, nil
}

func blankRow(row []string) bool {
	return lastNonBlank(row) < 0
}

func lastNonBlank(row []string) int {
	for i := len(row) - 1; i >= 0; i-- {
		if strings.TrimSpace(row[i]) != "" {
			return i
		}
	}
	return -1
}

var (
	nameHeaderKeys      = []string{"姓名", "名字", "真实姓名", "学生姓名", "成员姓名", "name", "fullname", "studentname"}
	studentIDHeaderKeys = []string{"学号", "学生学号", "学生编号", "学籍号", "studentid", "studentno", "studentnumber"}
	headerNoise         = strings.NewReplacer(" ", "", "\u3000", "", "_", "", "-", "", ":", "", "：", "", "*", "",
		"(", "", ")", "", "（", "", "）", "", ".", "")
)

func headerKey(label string) string {
	return strings.ToLower(headerNoise.Replace(strings.TrimSpace(label)))
}

// suggestImportColumns proposes the name and student-ID columns from common header texts.
// It is only a suggestion: the administrator always confirms or overrides the mapping.
// An exact header match wins over a header that merely contains a key ("学生姓名" vs "姓名");
// a header containing "学号" is never proposed as the name column. -1 means no suggestion.
func suggestImportColumns(headers []importHeader) (nameColumn, studentIDColumn int) {
	studentIDColumn = findHeader(headers, studentIDHeaderKeys, -1, nil)
	nameColumn = findHeader(headers, nameHeaderKeys, studentIDColumn, func(key string) bool {
		return strings.Contains(key, "学号") || strings.Contains(key, "id") ||
			strings.Contains(key, "user") || strings.Contains(key, "账号")
	})
	return nameColumn, studentIDColumn
}

func findHeader(headers []importHeader, keys []string, skip int, reject func(string) bool) int {
	for _, exact := range []bool{true, false} {
		for _, h := range headers {
			key := headerKey(h.Label)
			if h.Index == skip || key == "" || (reject != nil && !exact && reject(key)) {
				continue
			}
			for _, candidate := range keys {
				if (exact && key == candidate) || (!exact && strings.Contains(key, candidate)) {
					return h.Index
				}
			}
		}
	}
	return -1
}
