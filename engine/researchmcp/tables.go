package main

import (
	"bytes"
	"errors"
	"golang.org/x/net/html"
	"strconv"
	"strings"
	"time"
)

type tables struct {
	title, text string
	rows        [][]string
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

type tableReader struct {
	page            tables
	body, cell      strings.Builder
	row             []string
	inCell, inTitle bool
}

func parseTables(raw []byte) tables {
	z := html.NewTokenizer(bytes.NewReader(raw))
	var r tableReader
	for {
		switch z.Next() {
		case html.ErrorToken:
			r.page.text = clean(r.body.String())
			return r.page
		case html.TextToken:
			r.write(string(z.Text()))
		case html.StartTagToken:
			name, _ := z.TagName()
			r.start(string(name), z)
		case html.EndTagToken:
			name, _ := z.TagName()
			r.close(string(name))
		}
	}
}
func (t *tableReader) write(value string) {
	if t.inTitle {
		t.page.title += value
	}
	t.body.WriteString(" " + value)
	if t.inCell {
		t.cell.WriteString(" " + value)
	}
}
func (t *tableReader) start(name string, z *html.Tokenizer) {
	switch name {
	case "style", "script":
		z.Next()
	case "title":
		t.inTitle = true
	case "tr":
		t.row = nil
	case "td", "th":
		t.inCell = true
		t.cell.Reset()
	}
}
func (t *tableReader) close(name string) {
	switch name {
	case "title":
		t.inTitle = false
	case "table":
		// Keep later unrelated tables from inheriting a header from a previous one.
		t.page.rows = append(t.page.rows, nil)
	case "td", "th":
		t.inCell = false
		t.row = append(t.row, clean(t.cell.String()))
	case "tr":
		if len(t.row) > 0 {
			t.page.rows = append(t.page.rows, t.row)
		}
	}
}

func amount(raw string) (float64, error) {
	v := strings.NewReplacer(",", "", "$", "", "%", "", "±", "", " ", "").Replace(raw)
	n, err := strconv.ParseFloat(v, 64)
	if err != nil || !(n >= 0 && n < 1e16) {
		return 0, errors.New("数值缺失或过大")
	}
	return n, nil
}
func isoDate(raw string) string {
	t, err := time.Parse("Jan 2, 2006", raw)
	if err != nil {
		return ""
	}
	return t.Format(time.DateOnly)
}
