package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/orshih6/emartmallctl/internal/api"
	"github.com/orshih6/emartmallctl/internal/session"
)

// fake is a stand-in for the Emart API. Answers are keyed by "METHOD /path".
type fake struct {
	t       *testing.T
	mu      sync.Mutex
	answers map[string]string
	got     []*http.Request
	bodies  []string
}

func newFake(t *testing.T, answers map[string]string) *httptest.Server {
	f := &fake{t: t, answers: answers}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	t.Setenv("EMARTMALL_API_URL", srv.URL)
	t.Setenv("EMARTMALLCTL_HOME", t.TempDir())
	fakes[srv.URL] = f
	return srv
}

var fakes = map[string]*fake{}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.got = append(f.got, r)
	f.bodies = append(f.bodies, string(b))
	f.mu.Unlock()
	key := r.Method + " " + r.URL.Path
	if r.Header.Get("Authorization") == "Bearer " && needsAuth(r.URL.Path) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	data, ok := f.answers[key]
	if !ok {
		f.t.Errorf("unexpected request %s", key)
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if strings.HasPrefix(data, "!") { // a refusal: "!code|data"
		code, d, _ := strings.Cut(data[1:], "|")
		w.Write([]byte(`{"success":false,"message":null,"data":` + d + `,"code":"` + code + `"}`))
		return
	}
	w.Write([]byte(`{"success":true,"message":"Амжилттай","data":` + data + `,"code":null}`))
}

func needsAuth(p string) bool {
	return strings.HasPrefix(p, "/basket") || strings.HasPrefix(p, "/customer") || strings.HasPrefix(p, "/order")
}

func run1(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	root := NewRoot()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	root.SetArgs(args)
	err := root.ExecuteContext(context.Background())
	return out.String(), errOut.String(), err
}

func signIn(t *testing.T, store string) {
	t.Helper()
	if err := session.Save(&session.Session{Token: "tok", CustomerID: 7, Name: "Test", Store: store, StoreChecked: true, SavedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

const searchAnswer = `{"hits":{"total":{"value":2,"relation":"eq"},"hits":[
 {"_source":{"skucd":"111","title":"Сүү","back":"1л","price":5000,"currentprice":4000,"discountprice":4000,"salepercent":20,"isavailable":true}},
 {"_source":{"skucd":"222","title":"Чинжүү","price":5445,"currentprice":5445,"issalekg":true,"pricetag":"550гр","saleweight":550,"isavailable":false}}]},
 "aggregations":{"brands":{"buckets":{"buckets":[{"key":"5&&Сайн&&Sain&&img","doc_count":2}]}},
  "categories":{"buckets":[{"key":"2&&Хүнс&&Food","doc_count":2,"buckets":{"buckets":[{"key":"19&&Сүү&&Milk","doc_count":1}]}}]},
  "min_price":{"value":4000},"max_price":{"value":5445}}}`

func TestSearchSendsTheSitesBodyAndShowsPrices(t *testing.T) {
	srv := newFake(t, map[string]string{"POST /search/elastic": searchAnswer})
	out, _, err := run1(t, "search", "сүү", "--sort", "price", "--limit", "5", "--page", "2", "--facets")
	if err != nil {
		t.Fatal(err)
	}
	f := fakes[srv.URL]
	var body map[string]any
	json.Unmarshal([]byte(f.bodies[0]), &body)
	if body["value"] != "сүү" || body["orderColumn"] != "currentprice_asc" || body["startsWith"] != 5.0 || body["rowCount"] != 5.0 {
		t.Errorf("body = %v", body)
	}
	for _, want := range []string{"4,000₮ (was 5,000₮, -20%)", "550гр portion, 9,900₮/kg", "[out of stock]", "Сайн", "    19", "page 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestSearchSortsTheSiteHonours(t *testing.T) {
	if sortColumns["updated"] != "updateddate_desc" {
		t.Error("search must sort newest with updateddate_desc; date_desc is ignored by /search/elastic")
	}
	if _, ok := sortColumns["new"]; ok {
		t.Error(`"new" was a sort the API silently ignores`)
	}
}

func TestSignedInSearchUsesTheAddressStore(t *testing.T) {
	srv := newFake(t, map[string]string{
		"POST /search/elastic": searchAnswer,
		"GET /customer":        `{"main":{"sectorcd":null},"addrs":[{"ismain":1,"sectorcd":"07"}]}`,
	})
	if err := session.Save(&session.Session{Token: "tok", SavedAt: time.Now()}); err != nil { // an old session: no store yet
		t.Fatal(err)
	}
	if _, _, err := run1(t, "search", "x"); err != nil {
		t.Fatal(err)
	}
	f := fakes[srv.URL]
	last := f.got[len(f.got)-1]
	if last.Header.Get("x-store-x") != "07" {
		t.Errorf("x-store-x = %q, want 07", last.Header.Get("x-store-x"))
	}
	s, _ := session.Load()
	if s.Store != "07" || !s.StoreChecked {
		t.Errorf("store not remembered: %+v", s)
	}
	// Remembered: the next run does not ask again, and --store all sends none.
	n := len(f.got)
	if _, _, err := run1(t, "--store", "all", "search", "x"); err != nil {
		t.Fatal(err)
	}
	if len(f.got) != n+1 || f.got[n].Header.Get("x-store-x") != "" {
		t.Errorf("--store all: %d requests, header %q", len(f.got)-n, f.got[len(f.got)-1].Header.Get("x-store-x"))
	}
}

func TestDamagedSessionDoesNotBlockPublicCommands(t *testing.T) {
	newFake(t, map[string]string{"POST /search/elastic": searchAnswer})
	dir, _ := session.Dir()
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "session.json"), []byte("{bad"), 0o600)
	out, errOut, err := run1(t, "search", "x")
	if err != nil || !strings.Contains(out, "Сүү") || !strings.Contains(errOut, "warning") {
		t.Fatalf("err=%v out=%q errOut=%q", err, out, errOut)
	}
	if _, _, err := run1(t, "cart"); !errors.Is(err, api.ErrAuth) {
		t.Errorf("cart with a damaged session: %v", err)
	}
}

func TestAccountCommandsNeedLoginWithoutARequest(t *testing.T) {
	srv := newFake(t, map[string]string{})
	for _, args := range [][]string{{"cart"}, {"cart", "add", "1"}, {"wishlist"}, {"orders"}, {"addresses"}, {"viewed"}, {"whoami"}} {
		if _, _, err := run1(t, args...); !errors.Is(err, api.ErrAuth) {
			t.Errorf("%v: err = %v, want ErrAuth", args, err)
		}
	}
	if n := len(fakes[srv.URL].got); n != 0 {
		t.Errorf("%d requests sent while signed out", n)
	}
}

const cartAnswer = `[{"skucd":"111","title":"Кофены сүү","qty":2,"price":10680,"saleprice":9080,"amount":18160,"discountamount":3200,"salepercent":14.98},
 {"skucd":"222","title":"Чинжүү","qty":1,"price":5445,"amount":5445,"issalekg":true,"pricetag":"550гр","saleweight":550}]`

func TestCartShowsSalePriceAndSaving(t *testing.T) {
	newFake(t, map[string]string{"GET /basket/list": cartAnswer})
	signIn(t, "07")
	out, _, err := run1(t, "cart")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"9,080₮ (was 10,680₮, -15%)", "18,160₮", "23,605₮", "total before delivery", "3,200₮", "saved by sales", "550гр portion"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestCartWritesUseTheSitesPaths(t *testing.T) {
	srv := newFake(t, map[string]string{
		"POST /basket/add/111/3/0":   `{}`,
		"POST /basket/add/111/5/1":   `{}`,
		"DELETE /basket/delete/111/": `{}`,
		"DELETE /basket/clear":       `{}`,
		"GET /basket/list":           `[]`,
	})
	signIn(t, "07")
	for _, args := range [][]string{{"cart", "add", "111", "--qty", "3"}, {"cart", "set", "111", "5"}, {"cart", "remove", "111"}, {"cart", "clear", "--yes"}} {
		if _, _, err := run1(t, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}
	f := fakes[srv.URL]
	for _, r := range f.got {
		if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("x-store-x") != "07" {
			t.Errorf("%s %s: headers %v", r.Method, r.URL, r.Header)
		}
		if strings.HasPrefix(r.URL.Path, "/basket/add") || strings.HasPrefix(r.URL.Path, "/basket/delete") {
			if r.URL.Query().Get("skuseq") != "null" {
				t.Errorf("%s: skuseq = %q", r.URL, r.URL.Query().Get("skuseq"))
			}
		}
	}
	if _, _, err := run1(t, "cart", "clear"); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Errorf("clear without --yes: %v", err)
	}
	if _, _, err := run1(t, "cart", "set", "111", "0"); err == nil {
		t.Error("cart set 0 was accepted")
	}
}

func TestOutOfStockIsExplained(t *testing.T) {
	newFake(t, map[string]string{"POST /basket/add/111/9/0": `!200|{"values":["111","Сүү ","4"],"items":[]}`})
	signIn(t, "07")
	_, _, err := run1(t, "cart", "add", "111", "--qty", "9")
	var ae *api.Error
	if !errors.As(err, &ae) || !strings.Contains(err.Error(), "Сүү: not enough in stock") || !strings.Contains(err.Error(), "4 left") {
		t.Fatalf("err = %v", err)
	}
}

func TestBlockedPathsThroughTheCLI(t *testing.T) {
	srv := newFake(t, map[string]string{})
	signIn(t, "07")
	for _, p := range []string{"/basket/confirm", "/checkout/Paymenttypes", "/bank/tokenurl", "/payment/checkinvoice/1"} {
		_, _, err := run1(t, "api", p)
		var fe *api.ForbiddenError
		if !errors.As(err, &fe) {
			t.Errorf("api %s: %v", p, err)
		}
	}
	if n := len(fakes[srv.URL].got); n != 0 {
		t.Errorf("%d blocked requests reached the server", n)
	}
}

// No command may be named or described as a way to buy.
func TestNoCommandCanBuy(t *testing.T) {
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		name := strings.ToLower(c.Name())
		for _, bad := range []string{"checkout", "pay", "confirm", "order-now", "buy", "purchase"} {
			if strings.Contains(name, bad) {
				t.Errorf("command %q looks like it buys", c.CommandPath())
			}
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(NewRoot())
}

func TestOrderShow(t *testing.T) {
	newFake(t, map[string]string{"GET /order/detail/5": `{"info":{"id":5,"ordernumber":"N5","orddate":"2026-03-25T15:26:48","customerstatusname":"Хүргэгдсэн","itemamount":10000,"totaldiscount":500,"deliveryamount":5000,"totalamount":15000,"paidamt":15000},
 "items":[{"skucd":"1","title":"Төмс","qty":0.55,"price":9900,"orderamount":5445},{"skucd":"2","title":"Талх","qty":1,"price":3000,"orderamount":3000,"isdelete":1}]}`})
	signIn(t, "07")
	out, _, err := run1(t, "orders", "show", "5")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"N5", "2026-03-25 15:26", "15,000₮", "0.55", "5,445₮", "[removed]"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestFormatting(t *testing.T) {
	cases := map[float64]string{0: "0₮", 500: "500₮", 5500: "5,500₮", 1234567: "1,234,567₮", -2500: "-2,500₮", 99.6: "100₮"}
	for in, want := range cases {
		if got := tugrik(in); got != want {
			t.Errorf("tugrik(%v) = %q, want %q", in, got, want)
		}
	}
	if got := perKg(rec{"issalekg": 1.0, "price": 5445.0, "saleweight": 550.0}); got != 9900 {
		t.Errorf("perKg = %v, want 9900", got)
	}
	if got := perKg(rec{"issalekg": false, "price": 5445.0, "saleweight": 550.0}); got != 0 {
		t.Errorf("perKg of a packaged product = %v", got)
	}
	if got := fullName(rec{"firstname": "Bat Gombo", "lastname": "Bat Gombo"}); got != "Bat Gombo" {
		t.Errorf("fullName = %q", got)
	}
	if got := fullName(rec{"firstname": "Bat", "lastname": "Gombo"}); got != "Bat Gombo" {
		t.Errorf("fullName = %q", got)
	}
}
