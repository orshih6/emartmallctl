// Package api is a small client for the JSON API behind www.emartmall.mn.
//
// Every answer comes wrapped in the same envelope:
//
//	{"success":true,"message":"Амжилттай","data":...,"code":null}
//
// The client unwraps it, turns success:false into an *Error, and refuses any
// path that could place an order or move money (see Forbidden).
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// DefaultBase is the API root the website itself uses.
const DefaultBase = "https://restapi.emartmall.mn:10443/mn/api"

// ErrAuth means the API answered 401/403: no session, or it has expired.
var ErrAuth = errors.New("not signed in, or the session has expired: run `emartmallctl login`")

// Error is an answer with success:false.
type Error struct {
	Status  int
	Message string
	Code    string
}

func (e *Error) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "request refused"
	}
	if e.Code != "" {
		return fmt.Sprintf("emartmall: %s (code %s)", msg, e.Code)
	}
	return "emartmall: " + msg
}

// NetError means the site could not be reached at all. For a write it does
// not mean nothing happened: the request may have arrived.
type NetError struct{ Err error }

func (e *NetError) Error() string {
	var ue *url.Error
	if errors.As(e.Err, &ue) {
		return "cannot reach emartmall.mn: " + ue.Err.Error()
	}
	return "cannot reach emartmall.mn: " + e.Err.Error()
}

func (e *NetError) Unwrap() error { return e.Err }

// ForbiddenError is returned before anything is sent when a path is one this
// tool never calls.
type ForbiddenError struct{ Path string }

func (e *ForbiddenError) Error() string {
	return fmt.Sprintf("%s is blocked: emartmallctl never checks out, pays, or touches cards or passwords", e.Path)
}

// forbiddenPrefixes are paths that confirm a cart, start a checkout, create or
// check a payment, or handle cards, loyalty points and passwords. They are
// refused in Do, so no command and no `api` call can reach them.
var forbiddenPrefixes = []string{
	"/basket/confirm",
	"/checkout",
	"/bank",
	"/payment",
	"/epass",
	"/golomtmerchant",
	"/candy",
	"/redpoint",
	"/lendmn",
	"/socialpay",
	"/merchant",
	"/order/changepayment",
	"/order/merchantpayorder",
	"/order/merchantcheckinvoice",
	"/order/company",
	"/customer/card",
	"/customer/bankcard",
	"/customer/checkchangepass",
	"/customer/putchangepass",
	"/customer/passreset",
	"/customer/checkpasswordkey",
	"/login/digipay",
	"/login/happypay",
	"/login/hipay",
}

// Forbidden reports whether path is one this tool must never call.
func Forbidden(path string) bool {
	p := strings.ToLower(path)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	// Collapse "//" and resolve "." / ".." so "/x/../checkout" cannot slip past.
	p = "/" + strings.Trim(p, "/")
	if u, err := url.Parse(p); err == nil {
		p = u.JoinPath().Path // cleans the path
	}
	for _, f := range forbiddenPrefixes {
		if p == f || strings.HasPrefix(p, f+"/") {
			return true
		}
	}
	return false
}

// Client talks to the API. The zero value is not usable; use New.
type Client struct {
	Base      string
	HTTP      *http.Client
	Token     string // bearer token from login; empty when signed out
	Store     string // x-store-x header, e.g. "03" (Emart) or "51" (NoBrand); empty = API default
	StoreType string // x-stcd-x header
}

// New returns a client for base (DefaultBase when empty).
func New(base string) *Client {
	if base == "" {
		base = DefaultBase
	}
	return &Client{
		Base: strings.TrimRight(base, "/"),
		HTTP: &http.Client{Timeout: 30 * time.Second},
	}
}

type envelope struct {
	Success bool            `json:"success"`
	Message *string         `json:"message"`
	Data    json.RawMessage `json:"data"`
	Code    *string         `json:"code"`
}

// Do sends one request and decodes the envelope's data into out (when out is
// not nil). It returns the raw data as well, for --json output. Requests are
// never retried: a cart change that timed out may still have happened.
func (c *Client) Do(ctx context.Context, method, path string, body, out any) (json.RawMessage, error) {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	if Forbidden(path) {
		return nil, &ForbiddenError{Path: path}
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "emartmallctl")
	// The site always sends "Bearer " even when signed out; the API expects the header.
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if c.Store != "" {
		req.Header.Set("x-store-x", c.Store)
	}
	if c.StoreType != "" {
		req.Header.Set("x-stcd-x", c.StoreType)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &NetError{Err: err}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, ErrAuth
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		if resp.StatusCode >= 400 {
			return nil, &Error{Status: resp.StatusCode, Message: http.StatusText(resp.StatusCode)}
		}
		return nil, fmt.Errorf("emartmall: unexpected answer (%d): %.200s", resp.StatusCode, raw)
	}
	if !env.Success || resp.StatusCode >= 400 {
		e := &Error{Status: resp.StatusCode}
		if env.Message != nil {
			e.Message = *env.Message
		}
		if env.Code != nil {
			e.Code = *env.Code
		}
		if e.Message == "" {
			e.Message = explain(e.Code, env.Data)
		}
		return env.Data, e
	}
	if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return env.Data, fmt.Errorf("emartmall: decoding %s: %w", path, err)
		}
	}
	return env.Data, nil
}

// Get is Do with GET.
func (c *Client) Get(ctx context.Context, path string, out any) (json.RawMessage, error) {
	return c.Do(ctx, http.MethodGet, path, nil, out)
}

// Seg escapes one path segment (search words are Cyrillic).
func Seg(s string) string { return url.PathEscape(s) }

// codeMessages are the site's own texts for refusals that come with no
// message (from its JS bundle). {name} and {qty} come from data.values.
var codeMessages = map[string]string{
	"200": "{name}: not enough in stock (нөөц хүрэлцэхгүй байна){left}",
	"201": "{name} in the cart is out of stock: check the cart",
	"202": "{name}: at most {qty} can be bought",
	"203": "{name} cannot be sold now: remove it from the cart",
	"204": "{name}: at least {qty} must be bought",
	"207": "{name}: at least {qty} must be bought",
	"208": "{name} from the order cannot be added; {qty} other products were added",
	"210": "products in the cart are out of stock: check the cart",
	"639": "{name} cannot be delivered",
}

func explain(code string, data json.RawMessage) string {
	tmpl, ok := codeMessages[code]
	if !ok {
		return ""
	}
	var d struct {
		Values []any `json:"values"`
	}
	_ = json.Unmarshal(data, &d)
	val := func(i int) string {
		if i < len(d.Values) && d.Values[i] != nil {
			return strings.TrimSpace(fmt.Sprint(d.Values[i]))
		}
		return "?"
	}
	name := val(1)
	if name == "?" {
		name = val(0)
	}
	left := ""
	if q := val(2); q != "?" && q != "0" {
		left = ", " + q + " left"
	} else if q == "0" {
		left = ", none left"
	}
	return strings.NewReplacer("{name}", name, "{qty}", val(2), "{left}", left).Replace(tmpl)
}
