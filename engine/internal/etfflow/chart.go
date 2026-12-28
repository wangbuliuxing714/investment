package etfflow

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

var asOf = regexp.MustCompile(`Flows through\s+([A-Z][a-z]{2} \d{1,2}, \d{4})`)
var amount = regexp.MustCompile(`^([+−-]?)\$([\d,]+(?:\.\d+)?)([kKMB]?)$`)

func chartUSD(raw string) (*float64, error) {
	if raw == "—" || raw == "-" {
		return nil, nil
	}
	m := amount.FindStringSubmatch(raw)
	if m == nil {
		return nil, invalid
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(m[2], ",", ""), 64)
	if err != nil {
		return nil, invalid
	}
	if m[1] == "−" || m[1] == "-" {
		v = -v
	}
	v *= map[string]float64{"": 1, "k": 1e3, "K": 1e3, "M": 1e6, "B": 1e9}[m[3]]
	return &v, nil
}

func dailyChart(fund string, body []byte) (series, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if !fundTitle(doc, fund) {
		return nil, invalid
	}
	match := asOf.FindStringSubmatch(text(doc))
	if match == nil {
		return nil, invalid
	}
	last, err := time.Parse("Jan 2, 2006", match[1])
	if err != nil {
		return nil, invalid
	}
	for n := range doc.Descendants() {
		if n.Data != "figure" {
			continue
		}
		for _, attr := range n.Attr {
			if attr.Key == "data-chart" && attr.Val == "daily-net-flows-1m" {
				return chartTable(fund, n, last)
			}
		}
	}
	return nil, invalid
}

func chartTable(fund string, figure *html.Node, last time.Time) (series, error) {
	var rows []Observation
	for n := range figure.Descendants() {
		if n.Data != "tr" || n.Parent.Data != "tbody" {
			continue
		}
		row := cells(n)
		if len(row) != 2 {
			return nil, invalid
		}
		d, err := chartDay(row[0], last)
		if err != nil {
			return nil, err
		}
		value, err := chartUSD(row[1])
		if err != nil {
			return nil, err
		}
		rows = append(rows, Observation{Date: d, Net: value})
	}
	if len(rows) == 0 || rows[len(rows)-1].Date != last.Format(time.DateOnly) {
		return nil, invalid
	}
	return series{fund: rows}, nil
}

func chartDay(label string, last time.Time) (string, error) {
	for _, year := range []int{last.Year(), last.Year() - 1} {
		d, err := time.Parse("Jan 2 2006", label+" "+strconv.Itoa(year))
		if err == nil && !d.After(last) && last.Sub(d) <= 35*24*time.Hour {
			return d.Format(time.DateOnly), nil
		}
	}
	return "", invalid
}

// Preserve earlier cached observations when the provider rolls its one-month window.
func mergeDays(old, current []Observation) []Observation {
	for i, row := range old {
		if row.Date >= current[0].Date {
			return append(old[:i:i], current...)
		}
	}
	return append(old, current...)
}
