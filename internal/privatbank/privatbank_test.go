package privatbank

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func newTestClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New("secret-token", "UA000000000000000000000000000")
	c.BaseURL = srv.URL
	return c
}

func checkHeaders(t *testing.T, r *http.Request) {
	t.Helper()
	if got := r.Header.Get("token"); got != "secret-token" {
		t.Errorf("token header = %q", got)
	}
	if got := r.Header.Get("Content-Type"); got != "application/json;charset=utf-8" {
		t.Errorf("Content-Type = %q", got)
	}
	if got := r.Header.Get("User-Agent"); got != "privatbank-tg-bot" {
		t.Errorf("User-Agent = %q", got)
	}
}

func TestInterimPaginationAndFilter(t *testing.T) {
	var calls []string
	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		checkHeaders(t, r)
		if r.URL.Path != "/api/statements/transactions/interim" {
			t.Errorf("path = %s", r.URL.Path)
		}
		q := r.URL.Query()
		if q.Get("acc") != "UA000000000000000000000000000" || q.Get("limit") != "100" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		calls = append(calls, q.Get("followId"))
		switch q.Get("followId") {
		case "":
			w.Write(fixture(t, "interim_page1.json"))
		case "620699370_online":
			w.Write(fixture(t, "interim_page2.json"))
		default:
			t.Errorf("unexpected followId %q", q.Get("followId"))
			w.WriteHeader(http.StatusBadRequest)
		}
	})

	txns, err := c.Interim(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != "" || calls[1] != "620699370_online" {
		t.Errorf("followId calls = %q", calls)
	}
	var keys []string
	for _, tx := range txns {
		keys = append(keys, TxnKey(tx))
	}
	want := "DNCHK0108B1WKX1,DNCHK0108B1WKX2"
	if got := strings.Join(keys, ","); got != want {
		t.Errorf("keys = %s, want %s", got, want)
	}
	if txns[0].AUT_CNTR_NAM != "ТОВ КЛІЄНТ" || txns[0].SUM != "5000.00" || txns[0].TRANTYPE != "C" {
		t.Errorf("decoded txn = %+v", txns[0])
	}
}

func TestInterimErrors(t *testing.T) {
	t.Run("http status", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		_, err := c.Interim(context.Background())
		if err == nil || !strings.Contains(err.Error(), "HTTP 503") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("api status", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"status":"ERROR","transactions":[]}`))
		})
		_, err := c.Interim(context.Background())
		if err == nil || !strings.Contains(err.Error(), "ERROR") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("token not leaked", func(t *testing.T) {
		c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
		_, err := c.Interim(context.Background())
		if err == nil || strings.Contains(err.Error(), "secret-token") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestReady(t *testing.T) {
	cases := []struct {
		name       string
		body       string
		status     int
		wantOK     bool
		wantReason string
		wantErr    bool
	}{
		{name: "ok", body: string(fixture(t, "settings_ok.json")), status: 200, wantOK: true},
		{name: "api error", body: `{"status":"ERROR","settings":{}}`, status: 200, wantReason: "API status: ERROR"},
		{name: "phase", body: `{"status":"SUCCESS","settings":{"phase":"END","work_balance":"N"}}`, status: 200, wantReason: "server phase: END"},
		{name: "work_balance", body: `{"status":"SUCCESS","settings":{"phase":"WRK","work_balance":"Y"}}`, status: 200, wantReason: "work_balance is Y"},
		{name: "http error", body: ``, status: 401, wantErr: true},
		{name: "bad json", body: `{`, status: 200, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				checkHeaders(t, r)
				if r.URL.Path != "/api/statements/settings" {
					t.Errorf("path = %s", r.URL.Path)
				}
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			})
			ok, reason, err := c.Ready(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if ok != tc.wantOK {
				t.Errorf("ok = %v, want %v", ok, tc.wantOK)
			}
			if !strings.Contains(reason, tc.wantReason) {
				t.Errorf("reason = %q, want contains %q", reason, tc.wantReason)
			}
		})
	}
}
