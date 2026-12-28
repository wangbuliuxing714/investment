package etfflow

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

func funds(d series) []string {
	names := make([]string, 0, len(d))
	for name := range d {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func text(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		b.WriteString(text(child))
	}
	return strings.TrimSpace(b.String())
}

func cells(row *html.Node) []string {
	var out []string
	for cell := row.FirstChild; cell != nil; cell = cell.NextSibling {
		if cell.Data == "th" || cell.Data == "td" {
			out = append(out, text(cell))
		}
	}
	return out
}

var ticker = regexp.MustCompile("^[A-Z]{2,6}$")

func header(row []string) []string {
	if len(row) < 3 || row[len(row)-1] != "Total" {
		return nil
	}
	if !ticker.MatchString(row[0]) {
		row = row[1:]
	}
	for _, name := range row[:len(row)-1] {
		if !ticker.MatchString(name) {
			return nil
		}
	}
	return row
}

func millions(raw string) (*float64, error) {
	if raw == "" || raw == "-" || raw == "–" {
		return nil, nil
	}
	raw = strings.ReplaceAll(raw, ",", "")
	if strings.HasPrefix(raw, "(") && strings.HasSuffix(raw, ")") {
		raw = "-" + raw[1:len(raw)-1]
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || math.Abs(n) > 1e8 {
		return nil, errors.New("基金金额格式已变化")
	}
	usd := math.Round(n * 1e6)
	return &usd, nil
}

func addDay(data series, names, values []string, date string) error {
	if len(names) != len(values) {
		return fmt.Errorf("%s 基金列数异常", date)
	}
	var missing []string
	day := make([]Observation, len(names))
	for i, name := range names {
		n, err := millions(values[i])
		if err != nil {
			return err
		}
		day[i] = Observation{Date: date, Net: n}
		if name == "Total" {
			if len(missing) == len(names)-1 {
				return nil
			}
			day[i].Missing = missing
		} else if n == nil {
			missing = append(missing, name)
		}
	}
	for i, name := range names {
		data[name] = append(data[name], day[i])
	}
	return nil
}

func cryptoFlows(body []byte) (series, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	data := series{}
	var names []string
	for n := range doc.Descendants() {
		if n.Data != "tr" {
			continue
		}
		row := cells(n)
		if len(row) == 0 {
			continue
		}
		if len(names) == 0 {
			names = header(row)
			continue
		}
		if row[0] == "Total" {
			break
		}
		day, err := time.Parse("2 Jan 2006", row[0])
		if err != nil {
			continue
		}
		if err := addDay(data, names, row[1:], day.Format(time.DateOnly)); err != nil {
			return nil, err
		}
	}
	if len(data["Total"]) == 0 {
		return nil, errors.New("未找到 ETF 日资金流表")
	}
	return data, nil
}
