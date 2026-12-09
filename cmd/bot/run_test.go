package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/vplvua/privatbank-telegram-bot/internal/privatbank"
	"github.com/vplvua/privatbank-telegram-bot/internal/storage"
	"github.com/vplvua/privatbank-telegram-bot/internal/telegram"
)

var now = time.Date(2026, 12, 9, 10, 5, 0, 0, time.UTC)

type fakeBank struct {
	ready     bool
	reason    string
	readyErr  error
	txns      []privatbank.Transaction
	interimOK bool
}

func (b *fakeBank) Ready(context.Context) (bool, string, error) { return b.ready, b.reason, b.readyErr }
func (b *fakeBank) Interim(context.Context) ([]privatbank.Transaction, error) {
	if !b.interimOK {
		return nil, errors.New("interim failed")
	}
	return b.txns, nil
}

type memStore struct {
	state *storage.State
	saves int
}

func (m *memStore) Load(context.Context) (*storage.State, error) {
	if m.state == nil {
		return nil, nil
	}
	s := *m.state
	return &s, nil
}
func (m *memStore) Save(_ context.Context, s storage.State) error {
	m.saves++
	m.state = &s
	return nil
}

// fakeSender returns errs[i] for the i-th call (nil when out of range).
type fakeSender struct {
	sent []telegram.Message
	errs []error
	n    int
}

func (f *fakeSender) Send(_ context.Context, m telegram.Message) error {
	i := f.n
	f.n++
	if i < len(f.errs) && f.errs[i] != nil {
		return f.errs[i]
	}
	f.sent = append(f.sent, m)
	return nil
}

func txn(ref, kind string) privatbank.Transaction {
	return privatbank.Transaction{
		TRANTYPE: kind, SUM: "100.00", CCY: "UAH", OSND: "purpose " + ref,
		AUT_CNTR_NAM: "ТОВ " + ref, DATE_TIME_DAT_OD_TIM_P: "09.12.2026 12:00:00",
		REF: ref, REFN: "1", PR_PR: "r", FL_REAL: "r",
	}
}

func recentHeartbeat() *time.Time {
	t := now.Add(-time.Hour)
	return &t
}

func newDeps(b *fakeBank, s *memStore, snd *fakeSender) deps {
	return deps{
		Bank: b, Store: s, Sender: snd,
		Now: func() time.Time { return now },
		Log: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	}
}

func keysOf(s *storage.State) string {
	var ks []string
	for _, e := range s.ProcessedKeys {
		ks = append(ks, e.Key)
	}
	return strings.Join(ks, ",")
}

func TestSkipWhenNotReady(t *testing.T) {
	b := &fakeBank{ready: false, reason: "server phase: END"}
	s, snd := &memStore{}, &fakeSender{}
	if err := run(context.Background(), newDeps(b, s, snd)); err != nil {
		t.Fatalf("skip must not be an error: %v", err)
	}
	if s.saves != 0 || len(snd.sent) != 0 {
		t.Error("skip must not save or send")
	}
}

func TestSettingsHTTPErrorFails(t *testing.T) {
	b := &fakeBank{readyErr: errors.New("HTTP 401")}
	if err := run(context.Background(), newDeps(b, &memStore{}, &fakeSender{})); err == nil {
		t.Fatal("want error")
	}
}

func TestColdStart(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C"), txn("B", "D")}}
	s, snd := &memStore{}, &fakeSender{}
	if err := run(context.Background(), newDeps(b, s, snd)); err != nil {
		t.Fatal(err)
	}
	if len(snd.sent) != 0 {
		t.Errorf("cold start sent %d messages", len(snd.sent))
	}
	if got := keysOf(s.state); got != "A1,B1" {
		t.Errorf("keys = %s", got)
	}
	if s.state.LastHeartbeatAt != nil || !s.state.CheckedAt.Equal(now) {
		t.Errorf("state = %+v", s.state)
	}
}

func TestDedupAndExpiry(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{
		txn("A", "C"), // known, fresh
		txn("B", "D"), // new
		txn("B", "D"), // duplicate within one response
	}}
	s := &memStore{state: &storage.State{
		ProcessedKeys: []storage.KeyEntry{
			{Key: "A1", AddedAt: now.Add(-47 * time.Hour)},
			{Key: "OLD1", AddedAt: now.Add(-49 * time.Hour)},
		},
		CheckedAt:       now.Add(-5 * time.Minute),
		LastHeartbeatAt: recentHeartbeat(),
	}}
	snd := &fakeSender{}
	if err := run(context.Background(), newDeps(b, s, snd)); err != nil {
		t.Fatal(err)
	}
	if len(snd.sent) != 1 || !strings.Contains(snd.sent[0].Text, "ТОВ B") || !snd.sent[0].HTML {
		t.Fatalf("sent = %+v", snd.sent)
	}
	if got := keysOf(s.state); got != "A1,B1" {
		t.Errorf("keys = %s (OLD1 must expire after 48h)", got)
	}
	if s.state.NotifiedSinceHeartbeat != 1 {
		t.Errorf("notifiedSinceHeartbeat = %d", s.state.NotifiedSinceHeartbeat)
	}
}

func TestKeyOlderThan48hIsResent(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C")}}
	s := &memStore{state: &storage.State{
		ProcessedKeys:   []storage.KeyEntry{{Key: "A1", AddedAt: now.Add(-48 * time.Hour)}},
		LastHeartbeatAt: recentHeartbeat(),
	}}
	snd := &fakeSender{}
	if err := run(context.Background(), newDeps(b, s, snd)); err != nil {
		t.Fatal(err)
	}
	if len(snd.sent) != 1 {
		t.Errorf("sent %d, want 1 (key exactly 48h old is expired, like the TS version)", len(snd.sent))
	}
}

func TestTransientFailureKeepsKeyForRetry(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C"), txn("B", "D"), txn("C", "C")}}
	s := &memStore{state: &storage.State{LastHeartbeatAt: recentHeartbeat()}}
	snd := &fakeSender{errs: []error{nil, &telegram.APIError{Status: 502}}}
	err := run(context.Background(), newDeps(b, s, snd))
	if !errors.Is(err, errDelivery) {
		t.Fatalf("err = %v, want errDelivery", err)
	}
	if got := keysOf(s.state); got != "A1" {
		t.Errorf("keys = %s, want only the delivered A1", got)
	}
	if snd.n != 2 {
		t.Errorf("send calls = %d, want 2 (stop after transient failure)", snd.n)
	}

	// Next pass: Telegram is back, B and C are delivered.
	snd2 := &fakeSender{}
	if err := run(context.Background(), newDeps(b, s, snd2)); err != nil {
		t.Fatal(err)
	}
	if len(snd2.sent) != 2 || keysOf(s.state) != "A1,B1,C1" {
		t.Errorf("retry sent %d, keys %s", len(snd2.sent), keysOf(s.state))
	}
}

func TestPermanentFailureFallsBackToPlainText(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C")}}
	s := &memStore{state: &storage.State{LastHeartbeatAt: recentHeartbeat()}}
	snd := &fakeSender{errs: []error{&telegram.APIError{Status: 400, Description: "can't parse entities"}}}
	if err := run(context.Background(), newDeps(b, s, snd)); err != nil {
		t.Fatal(err)
	}
	if len(snd.sent) != 1 || snd.sent[0].HTML || strings.Contains(snd.sent[0].Text, "<b>") {
		t.Fatalf("sent = %+v, want one plain-text message", snd.sent)
	}
	if keysOf(s.state) != "A1" {
		t.Errorf("keys = %s", keysOf(s.state))
	}
}

func TestPermanentFailureTwiceMarksProcessed(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C"), txn("B", "C")}}
	s := &memStore{state: &storage.State{LastHeartbeatAt: recentHeartbeat()}}
	perm := &telegram.APIError{Status: 400}
	snd := &fakeSender{errs: []error{perm, perm}}
	err := run(context.Background(), newDeps(b, s, snd))
	if !errors.Is(err, errDelivery) {
		t.Fatalf("err = %v, want errDelivery", err)
	}
	if keysOf(s.state) != "A1,B1" || len(snd.sent) != 1 {
		t.Errorf("keys = %s, sent = %d", keysOf(s.state), len(snd.sent))
	}
}

func TestHeartbeat(t *testing.T) {
	old := now.Add(-24 * time.Hour)
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C")}}
	s := &memStore{state: &storage.State{LastHeartbeatAt: &old, NotifiedSinceHeartbeat: 4}}
	snd := &fakeSender{}
	if err := run(context.Background(), newDeps(b, s, snd)); err != nil {
		t.Fatal(err)
	}
	if len(snd.sent) != 2 {
		t.Fatalf("sent %d, want txn + heartbeat", len(snd.sent))
	}
	hb := snd.sent[1].Text
	if !strings.Contains(hb, "Бот працює") || !strings.Contains(hb, "09.12.2026, 12:05") || !strings.Contains(hb, ": 5") {
		t.Errorf("heartbeat = %q", hb)
	}
	if s.state.LastHeartbeatAt == nil || !s.state.LastHeartbeatAt.Equal(now) || s.state.NotifiedSinceHeartbeat != 0 {
		t.Errorf("state = %+v", s.state)
	}
}

func TestHeartbeatFailureRetriesLater(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true}
	s := &memStore{state: &storage.State{NotifiedSinceHeartbeat: 2}}
	snd := &fakeSender{errs: []error{errors.New("timeout")}}
	err := run(context.Background(), newDeps(b, s, snd))
	if !errors.Is(err, errDelivery) {
		t.Fatalf("err = %v", err)
	}
	if s.state.LastHeartbeatAt != nil || s.state.NotifiedSinceHeartbeat != 2 {
		t.Errorf("state = %+v", s.state)
	}
}

func TestNoHeartbeatWhenTelegramDown(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C")}}
	s := &memStore{state: &storage.State{}}
	snd := &fakeSender{errs: []error{errors.New("connection refused")}}
	run(context.Background(), newDeps(b, s, snd))
	if snd.n != 1 {
		t.Errorf("send calls = %d, want 1", snd.n)
	}
}

func TestDryRunDoesNotSave(t *testing.T) {
	b := &fakeBank{ready: true, interimOK: true, txns: []privatbank.Transaction{txn("A", "C")}}
	inner := &memStore{state: &storage.State{LastHeartbeatAt: recentHeartbeat()}}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	d := newDeps(b, inner, nil)
	d.Store = storage.DryRunStore{Store: inner, Log: log}
	d.Sender = telegram.DryRunSender{Log: log}
	if err := run(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if inner.saves != 0 {
		t.Errorf("dry run saved state %d times", inner.saves)
	}
}

func TestInterimErrorFails(t *testing.T) {
	b := &fakeBank{ready: true}
	s := &memStore{}
	if err := run(context.Background(), newDeps(b, s, &fakeSender{})); err == nil || s.saves != 0 {
		t.Fatalf("err = %v, saves = %d", err, s.saves)
	}
}
