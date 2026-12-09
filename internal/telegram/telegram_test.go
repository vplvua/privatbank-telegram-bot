package telegram

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vplvua/privatbank-telegram-bot/internal/privatbank"
)

func TestFormatAmount(t *testing.T) {
	cases := map[string]string{
		"0":          "0,00",
		"0.00":       "0,00",
		"5":          "5,00",
		"120.5":      "120,50",
		"999.99":     "999,99",
		"1234.5":     "1 234,50",
		"5000.00":    "5 000,00",
		"1234567.5":  "1 234 567,50",
		"100000":     "100 000,00",
		"-1234.5":    "-1 234,50",
		"not-number": "not-number",
	}
	for in, want := range cases {
		if got := FormatAmount(in); got != want {
			t.Errorf("FormatAmount(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFormatDateTime(t *testing.T) {
	cases := map[string]string{
		"02.04.2026 14:32:00": "02.04.2026 14:32",
		"02.04.2026 14:32:15": "02.04.2026 14:32:15",
		"02.04.2026 14:00:00": "02.04.2026 14:00",
	}
	for in, want := range cases {
		if got := FormatDateTime(in); got != want {
			t.Errorf("FormatDateTime(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEscapeHTML(t *testing.T) {
	got := EscapeHTML(`<b>Tom & "Jerry"</b>`)
	want := `&lt;b&gt;Tom &amp; "Jerry"&lt;/b&gt;`
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestFormatTransaction(t *testing.T) {
	credit := privatbank.Transaction{
		TRANTYPE: "C", SUM: "5000.00", CCY: "UAH",
		AUT_CNTR_NAM: "ТОВ КЛІЄНТ", OSND: "Оплата за послуги згідно договору №123",
		DATE_TIME_DAT_OD_TIM_P: "02.04.2026 14:32:00",
	}
	want := "🟢 <b>Надходження</b>\n+5 000,00 UAH\nТОВ КЛІЄНТ\nОплата за послуги згідно договору №123\n02.04.2026 14:32"
	if got := FormatTransaction(credit); got != want {
		t.Errorf("credit:\n got %q\nwant %q", got, want)
	}

	debit := privatbank.Transaction{
		TRANTYPE: "D", SUM: "1234.50", CCY: "UAH",
		AUT_CNTR_NAM: `ТОВ "<Ромашка> & Ко"`, OSND: "Комісія <банку>",
		DATE_TIME_DAT_OD_TIM_P: "02.04.2026 15:00:00",
	}
	want = "🔴 <b>Списання</b>\n-1 234,50 UAH\nТОВ \"&lt;Ромашка&gt; &amp; Ко\"\nКомісія &lt;банку&gt;\n02.04.2026 15:00"
	if got := FormatTransaction(debit); got != want {
		t.Errorf("debit:\n got %q\nwant %q", got, want)
	}

	plain := StripHTML(FormatTransaction(debit))
	wantPlain := "🔴 Списання\n-1 234,50 UAH\nТОВ \"<Ромашка> & Ко\"\nКомісія <банку>\n02.04.2026 15:00"
	if plain != wantPlain {
		t.Errorf("plain:\n got %q\nwant %q", plain, wantPlain)
	}
}

func TestFormatHeartbeatKyiv(t *testing.T) {
	winter := time.Date(2026, 12, 9, 10, 5, 0, 0, time.UTC) // UTC+2
	want := "💚 <b>Бот працює</b>\nОстання перевірка: 09.12.2026, 12:05\nСповіщень з останнього heartbeat: 3"
	if got := FormatHeartbeat(winter, 3); got != want {
		t.Errorf("winter:\n got %q\nwant %q", got, want)
	}
	summer := time.Date(2026, 7, 1, 21, 30, 0, 0, time.UTC) // UTC+3
	if got := FormatKyivTime(summer); got != "02.07.2026, 00:30" {
		t.Errorf("summer = %q", got)
	}
}

func TestClientSend(t *testing.T) {
	var got sendMessageRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/botTOKEN/sendMessage" || r.Method != http.MethodPost {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		json.NewDecoder(r.Body).Decode(&got)
		w.Write([]byte(`{"ok":true,"result":{}}`))
	}))
	defer srv.Close()

	c := New("TOKEN", "42")
	c.BaseURL = srv.URL
	if err := c.Send(context.Background(), Message{Text: "<b>hi</b>", HTML: true}); err != nil {
		t.Fatal(err)
	}
	if got.ChatID != "42" || got.Text != "<b>hi</b>" || got.ParseMode != "HTML" {
		t.Errorf("request = %+v", got)
	}
}

func TestClientSendErrors(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		permanent bool
	}{
		{"bad request", 400, `{"ok":false,"error_code":400,"description":"Bad Request: can't parse entities"}`, true},
		{"forbidden", 403, `{"ok":false,"description":"Forbidden: bot was blocked by the user"}`, true},
		{"rate limit", 429, `{"ok":false,"description":"Too Many Requests","parameters":{"retry_after":7}}`, false},
		{"server", 502, `Bad Gateway`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c := New("TOKEN", "42")
			c.BaseURL = srv.URL
			err := c.Send(context.Background(), Message{Text: "x"})
			if err == nil {
				t.Fatal("want error")
			}
			if IsPermanent(err) != tc.permanent {
				t.Errorf("IsPermanent = %v, want %v (err %v)", IsPermanent(err), tc.permanent, err)
			}
		})
	}
}

func TestClientSendNetworkErrorHidesToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Close() // connection refused

	c := New("SECRET123", "42")
	c.BaseURL = srv.URL
	err := c.Send(context.Background(), Message{Text: "x"})
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), "SECRET123") {
		t.Errorf("error leaks token: %v", err)
	}
	if IsPermanent(err) {
		t.Error("network error must be transient")
	}
}
