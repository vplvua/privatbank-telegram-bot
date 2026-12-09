package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
)

// File stores State as a JSON file (same format as the Redis value).
// Writes are atomic: temp file in the same directory, fsync, rename.
type File struct {
	Path string
}

// NewFile returns a file store for path.
func NewFile(path string) *File { return &File{Path: path} }

// Load implements Store. A missing file is a cold start, but a missing
// directory is an error: it usually means the volume is not mounted, and a
// silent cold start on every run would suppress all notifications.
func (f *File) Load(_ context.Context) (*State, error) {
	dir := filepath.Dir(f.Path)
	if st, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("state dir %s: %w (is the volume mounted?)", dir, err)
	} else if !st.IsDir() {
		return nil, fmt.Errorf("state dir %s is not a directory", dir)
	}
	// Fail before any message is sent if Save is bound to fail later;
	// otherwise the same transactions would be re-sent on every run.
	if err := probeWritable(dir); err != nil {
		return nil, err
	}

	b, err := os.ReadFile(f.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read state file: %w", err)
	}
	var s State
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("decode state file %s: %w", f.Path, err)
	}
	return &s, nil
}

func probeWritable(dir string) error {
	tmp, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return fmt.Errorf("state dir %s is not writable: %w (on Railway set RAILWAY_RUN_UID=0)", dir, err)
	}
	tmp.Close()
	os.Remove(tmp.Name())
	return nil
}

// Save implements Store.
func (f *File) Save(_ context.Context, s State) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	dir := filepath.Dir(f.Path)
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp state file: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // no-op after a successful rename

	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("write state file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync state file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close state file: %w", err)
	}
	if err := os.Rename(tmpName, f.Path); err != nil {
		return fmt.Errorf("replace state file: %w", err)
	}
	// Persist the rename itself. Best effort: not every platform allows it.
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// Seeded reads from Primary and, only when Primary has no state yet, falls
// back to Seed once. Writes always go to Primary. It is used to move state
// from Upstash to a file without a cold start.
type Seeded struct {
	Primary Store
	Seed    Store
	Log     *slog.Logger
}

// Load implements Store.
func (s Seeded) Load(ctx context.Context) (*State, error) {
	st, err := s.Primary.Load(ctx)
	if err != nil || st != nil {
		return st, err
	}
	st, err = s.Seed.Load(ctx)
	if err != nil {
		return nil, fmt.Errorf("seed state: %w", err)
	}
	if st != nil {
		s.Log.Info("state seeded from secondary store", "processed_keys", len(st.ProcessedKeys))
	}
	return st, nil
}

// Save implements Store.
func (s Seeded) Save(ctx context.Context, st State) error {
	return s.Primary.Save(ctx, st)
}
