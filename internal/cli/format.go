package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"text/tabwriter"
)

const siteURL = "https://www.emartmall.mn"

// tugrik formats 5500 as "5,500₮".
func tugrik(v float64) string {
	n := int64(math.Round(v))
	neg := n < 0
	if neg {
		n = -n
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String() + "₮"
	}
	return b.String() + "₮"
}

// priceText shows the current price, and the old one when it is discounted.
func priceText(price, current, discount, salePercent float64) string {
	if current == 0 {
		current = price
	}
	if discount > 0 && discount < price {
		current = discount
	}
	if current < price && price > 0 {
		pct := salePercent
		if pct == 0 {
			pct = math.Round((price - current) / price * 100)
		}
		return fmt.Sprintf("%s (was %s, -%.0f%%)", tugrik(current), tugrik(price), pct)
	}
	return tugrik(current)
}

func newTable(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// rec is a loosely typed API object. The cart, wishlist and order answers are
// read this way because their fields differ between screens of the site.
type rec map[string]any

func (r rec) str(keys ...string) string {
	for _, k := range keys {
		switch v := r[k].(type) {
		case string:
			if v != "" {
				return v
			}
		case float64:
			return strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(v)
		}
	}
	return ""
}

func (r rec) num(keys ...string) float64 {
	for _, k := range keys {
		switch v := r[k].(type) {
		case float64:
			return v
		case string:
			if f, err := strconv.ParseFloat(v, 64); err == nil {
				return f
			}
		}
	}
	return 0
}

// records finds the list of objects inside raw: the data itself when it is a
// list, otherwise the first list-of-objects field (sorted keys tried in the
// order given first).
func records(raw json.RawMessage, prefer ...string) []rec {
	var list []rec
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil
	}
	for _, k := range prefer {
		if v, ok := obj[k]; ok && json.Unmarshal(v, &list) == nil && len(list) > 0 {
			return list
		}
	}
	for _, v := range obj {
		if json.Unmarshal(v, &list) == nil && len(list) > 0 {
			return list
		}
	}
	return nil
}
