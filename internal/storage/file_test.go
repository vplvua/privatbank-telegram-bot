package storage

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFileMissingIsColdStart(t *testing.T) {
	f := NewFile(filepath.Join(t.TempDir(), "state.json"))
	s, err := f.Load(context.Background())
	if err != nil || s != nil {
		t.Fatalf("Load = %v, %v; want nil, nil", s, err)
	}
}

func TestFileMissingDirIsError(t *testing.T) {
	f := NewFile(filepath.Join(t.TempDir(), "not-mounted", "state.json"))
	_, err := f.Load(context.Background())
	if err == nil || !strings.Contains(err.Error(), "volume") {
		t.Fatalf("err = %v, want missing-dir error", err)
	}
}

func TestFileRoundTripAndFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	f := NewFile(path)
	hb := time.Date(2026, 12, 8, 10, 5, 0, 0, time.UTC)
	in := State{
		ProcessedKeys:          []KeyEntry{{Key: "A1", AddedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)}},
		CheckedAt:              time.Date(2026, 12, 9, 10, 5, 0, 0, time.UTC),
		LastHeartbeatAt:        &hb,
		NotifiedSinceHeartbeat: 1,
	}
	if err := f.Save(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	// Overwrite to exercise rename over an existing file.
	in.NotifiedSinceHeartbeat = 3
	if err := f.Save(context.Background(), in); err != nil {
		t.Fatal(err)
	}

	raw, _ := os.ReadFile(path)
	want := `{"processedKeys":[{"key":"A1","addedAt":"2026-12-09T10:00:00.000Z"}],"checkedAt":"2026-12-09T10:05:00.000Z","lastHeartbeatAt":"2026-12-08T10:05:00.000Z","notifiedSinceHeartbeat":3}`
	if string(raw) != want {
		t.Errorf("file:\n got %s\nwant %s", raw, want)
	}

	out, err := f.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if out.NotifiedSinceHeartbeat != 3 || len(out.ProcessedKeys) != 1 || !out.LastHeartbeatAt.Equal(hb) {
		t.Errorf("round trip = %+v", out)
	}

	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("leftover temp files: %v", entries)
	}
}

func TestFileReadsTSFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte(fixture(t, "ts_state.json")), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := NewFile(path).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ProcessedKeys) != 2 || s.LastHeartbeatAt == nil {
		t.Errorf("state = %+v", s)
	}
}

func TestFileCorruptIsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	os.WriteFile(path, []byte("{broken"), 0o600)
	if _, err := NewFile(path).Load(context.Background()); err == nil {
		t.Fatal("corrupt file must be an error, not a cold start")
	}
}

func TestSeededMovesStateWithoutColdStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	file := NewFile(path)
	up, upstash := newFakeUpstash(t)
	up.data[Key] = fixture(t, "ts_state.json")

	s := Seeded{Primary: file, Seed: upstash, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	st, err := s.Load(context.Background())
	if err != nil || st == nil || len(st.ProcessedKeys) != 2 {
		t.Fatalf("first load = %+v, %v; want seeded state", st, err)
	}
	if err := s.Save(context.Background(), *st); err != nil {
		t.Fatal(err)
	}
	if up.sets != 0 {
		t.Errorf("Seeded wrote to the seed store %d times", up.sets)
	}

	// Once the file exists, the seed is no longer consulted.
	delete(up.data, Key)
	st, err = s.Load(context.Background())
	if err != nil || st == nil || len(st.ProcessedKeys) != 2 {
		t.Fatalf("second load = %+v, %v; want state from file", st, err)
	}
}

func TestSeededBothEmptyIsColdStart(t *testing.T) {
	_, upstash := newFakeUpstash(t)
	s := Seeded{Primary: NewFile(filepath.Join(t.TempDir(), "s.json")), Seed: upstash, Log: slog.New(slog.NewJSONHandler(io.Discard, nil))}
	st, err := s.Load(context.Background())
	if err != nil || st != nil {
		t.Fatalf("Load = %+v, %v; want nil, nil", st, err)
	}
}

func TestFileReadOnlyDirIsError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	_, err := NewFile(filepath.Join(dir, "state.json")).Load(context.Background())
	if err == nil || !strings.Contains(err.Error(), "not writable") {
		t.Fatalf("err = %v, want not-writable error", err)
	}
}
