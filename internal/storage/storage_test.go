package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeUpstash emulates the Upstash REST root endpoint for GET and SET.
type fakeUpstash struct {
	data map[string]string
	sets int
}

func newFakeUpstash(t *testing.T) (*fakeUpstash, *Upstash) {
	t.Helper()
	f := &fakeUpstash{data: map[string]string{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer kv-token" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"WRONGPASS invalid password"}`))
			return
		}
		var args []string
		if err := json.NewDecoder(r.Body).Decode(&args); err != nil || len(args) < 2 {
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"error":"ERR bad command"}`))
			return
		}
		switch strings.ToUpper(args[0]) {
		case "GET":
			v, ok := f.data[args[1]]
			if !ok {
				w.Write([]byte(`{"result":null}`))
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"result": v})
		case "SET":
			f.data[args[1]] = args[2]
			f.sets++
			w.Write([]byte(`{"result":"OK"}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	return f, NewUpstash(srv.URL, "kv-token")
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

func TestLoadMissingIsColdStart(t *testing.T) {
	_, store := newFakeUpstash(t)
	s, err := store.Load(context.Background())
	if err != nil || s != nil {
		t.Fatalf("Load = %v, %v; want nil, nil", s, err)
	}
}

func TestLoadTSState(t *testing.T) {
	f, store := newFakeUpstash(t)
	f.data[Key] = fixture(t, "ts_state.json")

	s, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ProcessedKeys) != 2 || s.ProcessedKeys[0].Key != "DNCHK0108B1WKX1" {
		t.Fatalf("keys = %+v", s.ProcessedKeys)
	}
	wantAdded := time.Date(2026, 12, 8, 9, 15, 0, 123e6, time.UTC)
	if !s.ProcessedKeys[0].AddedAt.Equal(wantAdded) {
		t.Errorf("addedAt = %v, want %v", s.ProcessedKeys[0].AddedAt, wantAdded)
	}
	if !s.CheckedAt.Equal(time.Date(2026, 12, 9, 10, 5, 0, 456e6, time.UTC)) {
		t.Errorf("checkedAt = %v", s.CheckedAt)
	}
	if s.LastHeartbeatAt == nil || !s.LastHeartbeatAt.Equal(time.Date(2026, 12, 8, 10, 5, 0, 0, time.UTC)) {
		t.Errorf("lastHeartbeatAt = %v", s.LastHeartbeatAt)
	}
	if s.NotifiedSinceHeartbeat != 0 {
		t.Errorf("notifiedSinceHeartbeat = %d", s.NotifiedSinceHeartbeat)
	}
}

func TestLoadTSStateWithoutHeartbeat(t *testing.T) {
	f, store := newFakeUpstash(t)
	f.data[Key] = fixture(t, "ts_state_no_heartbeat.json")
	s, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s == nil || s.LastHeartbeatAt != nil || len(s.ProcessedKeys) != 0 {
		t.Errorf("state = %+v", s)
	}
}

func TestLoadLegacyFormatFails(t *testing.T) {
	f, store := newFakeUpstash(t)
	f.data[Key] = fixture(t, "legacy_state.json")
	_, err := store.Load(context.Background())
	if !errors.Is(err, ErrLegacyFormat) {
		t.Fatalf("err = %v, want ErrLegacyFormat", err)
	}
}

func TestSaveWritesTSFormat(t *testing.T) {
	f, store := newFakeUpstash(t)
	hb := time.Date(2026, 12, 8, 10, 5, 0, 0, time.UTC)
	in := State{
		ProcessedKeys: []KeyEntry{
			{Key: "A1", AddedAt: time.Date(2026, 12, 9, 12, 5, 0, 0, time.FixedZone("EET", 2*3600))},
		},
		CheckedAt:              time.Date(2026, 12, 9, 10, 5, 0, 789123456, time.UTC),
		LastHeartbeatAt:        &hb,
		NotifiedSinceHeartbeat: 2,
	}
	if err := store.Save(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	want := `{"processedKeys":[{"key":"A1","addedAt":"2026-12-09T10:05:00.000Z"}],"checkedAt":"2026-12-09T10:05:00.789Z","lastHeartbeatAt":"2026-12-08T10:05:00.000Z","notifiedSinceHeartbeat":2}`
	if got := f.data[Key]; got != want {
		t.Errorf("stored:\n got %s\nwant %s", got, want)
	}

	out, err := store.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if out.NotifiedSinceHeartbeat != 2 || len(out.ProcessedKeys) != 1 || !out.LastHeartbeatAt.Equal(hb) {
		t.Errorf("round trip = %+v", out)
	}
}

func TestSaveEmptyKeysIsArray(t *testing.T) {
	f, store := newFakeUpstash(t)
	if err := store.Save(context.Background(), State{CheckedAt: time.Unix(0, 0)}); err != nil {
		t.Fatal(err)
	}
	if got := f.data[Key]; !strings.Contains(got, `"processedKeys":[]`) || strings.Contains(got, "lastHeartbeatAt") {
		t.Errorf("stored = %s", got)
	}
}

func TestUpstashErrorDoesNotLeakToken(t *testing.T) {
	_, store := newFakeUpstash(t)
	store.Token = "wrong-secret"
	_, err := store.Load(context.Background())
	if err == nil || !strings.Contains(err.Error(), "WRONGPASS") || strings.Contains(err.Error(), "wrong-secret") {
		t.Fatalf("err = %v", err)
	}
}
