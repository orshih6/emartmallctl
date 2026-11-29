package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestForbidden(t *testing.T) {
	blocked := []string{
		"/basket/confirm", "/checkout/Paymenttypes", "/CHECKOUT/bankInfo", "/bank/socialpay",
		"/payment/checkinvoice/1", "/order/changepayment/5", "/order/merchantpayorder/",
		"/customer/card/pin/1", "/customer/bankcard", "/customer/putchangepass/x",
		"/x/../checkout/deliverytypes", "//checkout", "/checkout?x=1", "/candy/invoice",
	}
	for _, p := range blocked {
		if !Forbidden(p) {
			t.Errorf("Forbidden(%q) = false, want true", p)
		}
	}
	allowed := []string{
		"/basket/list", "/basket/add/123/1/0?skuseq=null", "/basket/clear", "/order/all",
		"/order/detail/1", "/customer/wishlist", "/customer/address", "/search/elastic",
		"/product/details/1", "/checkoutx", "/customer/cardinal",
	}
	for _, p := range allowed {
		if Forbidden(p) {
			t.Errorf("Forbidden(%q) = true, want false", p)
		}
	}
}

func TestBlockedPathIsNeverSent(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	c := New(srv.URL)
	_, err := c.Do(context.Background(), "GET", "/basket/confirm", nil, nil)
	var fe *ForbiddenError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want ForbiddenError", err)
	}
	if hits.Load() != 0 {
		t.Fatal("a blocked request reached the server")
	}
}

func TestEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			if r.Header.Get("Authorization") != "Bearer tok" || r.Header.Get("x-store-x") != "03" {
				t.Errorf("headers = %v", r.Header)
			}
			w.Write([]byte(`{"success":true,"message":"Амжилттай","data":{"n":3},"code":null}`))
		case "/refused":
			w.Write([]byte(`{"success":false,"message":"Буруу","data":null,"code":"100"}`))
		case "/auth":
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()
	c := New(srv.URL)
	c.Token, c.Store = "tok", "03"
	ctx := context.Background()

	var out struct{ N int }
	if _, err := c.Get(ctx, "/ok", &out); err != nil || out.N != 3 {
		t.Fatalf("ok: n=%d err=%v", out.N, err)
	}
	_, err := c.Get(ctx, "/refused", nil)
	var ae *Error
	if !errors.As(err, &ae) || ae.Code != "100" || ae.Message != "Буруу" {
		t.Fatalf("refused: %v", err)
	}
	if _, err := c.Get(ctx, "/auth", nil); !errors.Is(err, ErrAuth) {
		t.Fatalf("auth: %v", err)
	}
}

func TestRefusalWithoutMessageIsExplained(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"success":false,"message":null,"data":{"values":["123","Төмс ","0"],"items":[]},"code":"200"}`))
	}))
	defer srv.Close()
	_, err := New(srv.URL).Do(context.Background(), "POST", "/basket/add/123/1/0", nil, nil)
	if err == nil || err.Error() != "emartmall: Төмс: not enough in stock (нөөц хүрэлцэхгүй байна), none left (code 200)" {
		t.Fatalf("err = %v", err)
	}
}
