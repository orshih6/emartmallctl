package mcpserver

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/orshih6/emartmallctl/internal/api"
	"github.com/orshih6/emartmallctl/internal/session"
)

// Made-up products only: no real account data in tests.
const productJSON = `{"skucd":"1000000000001","title":"Test milk 1L","price":5000,"currentprice":4500,"discountprice":0,"salepercent":10,"brandnm":"Test brand","isavailable":true}`

type fake struct {
	mu     sync.Mutex
	writes []string
}

func ok(w http.ResponseWriter, data string) {
	w.Write([]byte(`{"success":true,"message":"ok","data":` + data + `,"code":null}`))
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet && r.URL.Path != "/search/elastic" {
		f.mu.Lock()
		f.writes = append(f.writes, r.Method+" "+r.URL.RequestURI())
		f.mu.Unlock()
	}
	p := r.URL.Path
	if (strings.HasPrefix(p, "/basket") || strings.HasPrefix(p, "/customer/") || strings.HasPrefix(p, "/order") || p == "/product/detail/1000000000001") &&
		r.Header.Get("Authorization") != "Bearer tok" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case p == "/search/elastic":
		ok(w, `{"hits":{"total":{"value":1,"relation":"eq"},"hits":[{"_source":`+productJSON+`}]},
"aggregations":{"brands":{"buckets":{"buckets":[{"key":"7&&Test brand&&Test brand&&x","doc_count":1}]}},"categories":{"buckets":[]}}}`)
	case p == "/product/details/1000000000001" || p == "/product/detail/1000000000001":
		ok(w, `{"products":`+productJSON+`}`)
	case p == "/basket/list":
		ok(w, `{"products":[{"skucd":"1000000000001","title":"Test milk 1L","qty":2,"price":5000,"saleprice":4500,"amount":9000,"discountamount":1000}]}`)
	case strings.HasPrefix(p, "/basket/add/"), p == "/customer/wishlist/1000000000001/0":
		ok(w, `null`)
	case p == "/customer/wishlist":
		ok(w, `[`+productJSON+`]`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func newServer(t *testing.T, f *fake, signedIn bool, opts Options) *Server {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := api.New(srv.URL)
	var sess *session.Session
	if signedIn {
		sess = &session.Session{Token: "tok", CustomerID: 1}
		c.Token = sess.Token
	}
	return New(c, sess, "test", opts)
}

func connect(t *testing.T, f *fake, signedIn bool, opts Options) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := newServer(t, f, signedIn, opts).MCP().Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	return names
}

func TestReadOnlyHasNoWriteTools(t *testing.T) {
	all := toolNames(t, connect(t, &fake{}, true, Options{}))
	ro := toolNames(t, connect(t, &fake{}, true, Options{ReadOnly: true}))
	if len(all) != len(ro)+len(writeTools) {
		t.Errorf("full %v, read-only %v", all, ro)
	}
	for _, n := range ro {
		if writeTools[n] {
			t.Errorf("read-only server offers %s", n)
		}
	}
}

// No tool may ever check out, order or pay.
func TestNoBuyingTool(t *testing.T) {
	for _, n := range New(nil, nil, "", Options{}).ToolNames() {
		for _, bad := range []string{"checkout", "order_", "pay", "confirm", "invoice"} {
			if strings.Contains(n, bad) {
				t.Errorf("tool %s looks like it buys", n)
			}
		}
	}
}

func TestSearchAndProduct(t *testing.T) {
	cs := connect(t, &fake{}, false, Options{})
	out, isErr := call(t, cs, "search_products", map[string]any{"query": "сүү"})
	if isErr || !strings.Contains(out, `"price": 4500`) || !strings.Contains(out, `"price_before_sale": 5000`) || !strings.Contains(out, `"name": "Test brand"`) {
		t.Errorf("search: %v %s", isErr, out)
	}
	out, isErr = call(t, cs, "get_product", map[string]any{"sku": "https://www.emartmall.mn/productdetail/1000000000001"})
	if isErr || !strings.Contains(out, `"brand": "Test brand"`) {
		t.Errorf("product: %v %s", isErr, out)
	}
}

func TestSignedOutAccountTools(t *testing.T) {
	f := &fake{}
	cs := connect(t, f, false, Options{})
	for name, args := range map[string]map[string]any{
		"view_cart": {}, "my_wishlist": {}, "my_orders": {}, "my_addresses": {},
		"cart_add": {"sku": "1000000000001", "confirm": true},
	} {
		out, isErr := call(t, cs, name, args)
		if !isErr || !strings.Contains(out, "not signed in: run `emartmallctl login`") {
			t.Errorf("%s: %v %s", name, isErr, out)
		}
	}
	if len(f.writes) != 0 {
		t.Errorf("signed out, writes were sent: %v", f.writes)
	}
}

func TestWriteNeedsConfirm(t *testing.T) {
	f := &fake{}
	cs := connect(t, f, true, Options{})
	out, isErr := call(t, cs, "cart_add", map[string]any{"sku": "1000000000001", "quantity": 2})
	if isErr || !strings.Contains(out, `"changed": false`) || !strings.Contains(out, "Test milk 1L") || len(f.writes) != 0 {
		t.Fatalf("preview: %v %s writes=%v", isErr, out, f.writes)
	}
	out, isErr = call(t, cs, "wishlist_add", map[string]any{"sku": "1000000000001"})
	if isErr || !strings.Contains(out, `"changed": false`) || len(f.writes) != 0 {
		t.Fatalf("wishlist preview: %v %s writes=%v", isErr, out, f.writes)
	}
	out, isErr = call(t, cs, "cart_add", map[string]any{"sku": "1000000000001", "quantity": 2, "confirm": true})
	if isErr || !strings.Contains(out, `"changed": true`) || !strings.Contains(out, `"total_before_delivery": 9000`) ||
		len(f.writes) != 1 || f.writes[0] != "POST /basket/add/1000000000001/2/0?skuseq=null" {
		t.Fatalf("confirm: %v %s writes=%v", isErr, out, f.writes)
	}
}

func TestHTTPNeedsBearerToken(t *testing.T) {
	const token = "0123456789abcdef-test"
	s := newServer(t, &fake{}, false, Options{})
	if _, err := s.Handler("short"); err == nil {
		t.Fatal("a short token was accepted")
	}
	h, err := s.Handler(token)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "ok" {
		t.Errorf("healthz: %d %q", resp.StatusCode, body)
	}

	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	for name, auth := range map[string]string{
		"missing": "", "wrong": "Bearer not-the-right-token-x", "bare token": token,
		"lowercase scheme": "bearer " + token, "token prefix": "Bearer " + token[:10],
	} {
		req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(init))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, resp.StatusCode)
		}
	}

	// With the right token a real client connects and calls a tool.
	hc := &http.Client{Transport: bearer{token: token, rt: http.DefaultTransport}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: hc, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	if out, isErr := call(t, cs, "search_products", map[string]any{"query": "milk"}); isErr || !strings.Contains(out, "Test milk 1L") {
		t.Errorf("search over HTTP: %v %s", isErr, out)
	}
}

type bearer struct {
	token string
	rt    http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.rt.RoundTrip(r)
}
