package stillfile

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func number(b []byte) (int, error) { return strconv.Atoi(string(b)) }

func TestInitialRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "counter")
	write(t, path, "42")
	ctx := context.Background()
	for _, opts := range []Options{
		{Interval: 0, MaxBytes: 10},
		{Interval: -1, MaxBytes: 10},
		{Interval: time.Hour, MaxBytes: 0},
		{Interval: time.Hour, MaxBytes: -10},
	} {
		if _, err := Watch(ctx, path, number, opts); !errors.Is(err, ErrInvalidOptions) {
			t.Fatalf("options %+v: %v", opts, err)
		}
	}

	opts := Options{Interval: time.Hour, MaxBytes: 2}
	if _, err := Watch(ctx, dir, number, opts); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("directory: %v", err)
	}
	if _, err := Watch(ctx, filepath.Join(dir, "missing"), number, opts); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := Watch[int](ctx, path, nil, opts); err == nil {
		t.Fatal("accepted nil decoder")
	}
	expired, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := Watch(expired, path, number, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled initialization: %v", err)
	}
	for _, size := range []int64{2, math.MaxInt64} {
		cfg, err := Watch(ctx, path, number, Options{Interval: time.Hour, MaxBytes: size})
		if err != nil {
			t.Fatal(err)
		}
		cfg.Close()
		if v, ver := cfg.Current(); v != 42 || ver != 1 {
			t.Fatalf("initial snapshot: %d v%d", v, ver)
		}
		if _, open := <-cfg.Changes(); open {
			t.Fatal("unexpected initial event")
		}
	}
	write(t, path, "123")
	if _, err := Watch(ctx, path, number, opts); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized file: %v", err)
	}
	write(t, path, "x")
	if _, err := Watch(ctx, path, number, opts); !errors.Is(err, strconv.ErrSyntax) {
		t.Fatalf("decode: %v", err)
	}
}

// Step the real poller manually so transient file states are deterministic.
func TestStableSnapshots(t *testing.T) {
	path := filepath.Join(t.TempDir(), "counter")
	calls := 0
	observer, err := NewObserver([]byte("1"), func(b []byte) (int, error) {
		calls++
		n, err := number(b)
		b[0] = '!' // Mutation must not affect the accepted bytes.
		return n, err
	}, 2)
	if err != nil {
		t.Fatal(err)
	}
	calls = 0
	cfg := &Live[int]{observer: observer, changes: make(chan Event, 1)}
	m := monitor[int]{path: path, live: cfg}
	poll := func() { m.poll(context.Background()) }
	check := func(want int, version uint64) {
		t.Helper()
		if got, ver := cfg.Current(); got != want || ver != version {
			t.Fatalf("got %d v%d, want %d v%d", got, ver, want, version)
		}
	}
	receive := func(version uint64, cause error) {
		t.Helper()
		select {
		case e := <-cfg.Changes():
			if !errors.Is(e.Err, cause) || e.Version != version {
				t.Fatalf("got %+v, want version %d and error %v", e, version, cause)
			}
		default:
			t.Fatal("missing event")
		}
	}

	write(t, path, "2")
	poll()
	write(t, path, "3")
	poll()
	check(1, 1)
	if calls != 0 {
		t.Fatal("decoded a transient value")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	poll()
	receive(1, fs.ErrNotExist)
	write(t, path, "3")
	poll()
	check(1, 1) // A read error broke the pair.
	poll()
	receive(2, nil)
	check(3, 2)

	poll()
	poll()
	if calls != 1 {
		t.Fatalf("unchanged bytes were decoded again, calls=%d", calls)
	}
	write(t, path, "x")
	poll()
	poll()
	receive(2, strconv.ErrSyntax)
	check(3, 2)
	write(t, path, "999")
	poll()
	receive(2, ErrTooLarge)
	check(3, 2)

	write(t, path, "4")
	poll()
	poll()
	write(t, path, "5")
	poll()
	poll()
	check(5, 4)
	receive(4, nil) // Version 3 was displaced, not queued.
	if len(cfg.Changes()) != 0 {
		t.Fatal("retained more than one event")
	}
}

func TestEmptyFileCanBeStable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "message")
	write(t, path, "")
	observer, err := NewObserver([]byte("old"), func(b []byte) (string, error) { return string(b), nil }, 3)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Live[string]{observer: observer, changes: make(chan Event, 1)}
	m := monitor[string]{path: path, live: cfg}
	m.poll(context.Background())
	if _, ver := cfg.Current(); ver != 1 {
		t.Fatal("published on the first observation")
	}
	m.poll(context.Background())
	if val, ver := cfg.Current(); val != "" || ver != 2 {
		t.Fatalf("empty snapshot: %q v%d", val, ver)
	}
}

func TestReplacementAndShutdown(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	next := filepath.Join(dir, "temp")
	write(t, path, "1")
	write(t, next, "2")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg, err := Watch(ctx, path, number, Options{Interval: time.Millisecond, MaxBytes: 64})
	if err != nil {
		t.Fatal(err)
	}
	defer cfg.Close()
	if err := os.Rename(next, path); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case ev, ok := <-cfg.Changes():
			if !ok {
				t.Fatal("closed before publication")
			}
			if ev.Err != nil {
				continue // A platform may briefly hide the file during rename.
			}
			if ev.Version != 2 {
				t.Fatalf("unexpected event: %+v", ev)
			}
		case <-timeout:
			t.Fatal("timed out waiting for replacement")
		}
		break
	}

	cancel()
	select {
	case _, ok := <-cfg.Changes():
		if ok {
			t.Fatal("unexpected extra event")
		}
	case <-timeout:
		t.Fatal("cancellation did not stop the watcher")
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cfg.Close()
			if v, ver := cfg.Current(); v != 2 || ver != 2 {
				t.Errorf("final snapshot: %d v%d", v, ver)
			}
		}()
	}
	wg.Wait()
}
