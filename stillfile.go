// Package stillfile watches small regular files by polling their paths.
// Readers keep the last valid snapshot while a replacement is incomplete,
// missing, too large or rejected by the application's decoder.
package stillfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"sync"
	"time"
)

var (
	// ErrInvalidOptions means Interval or MaxBytes was not positive.
	ErrInvalidOptions = errors.New("stillfile: Interval and MaxBytes must be positive")
	// ErrTooLarge means the file exceeded the configured byte limit.
	ErrTooLarge = errors.New("stillfile: file exceeds MaxBytes")
	// ErrNotRegular means the path did not refer to a regular file.
	ErrNotRegular = errors.New("stillfile: expected a regular file")
)

// Options controls the polling interval and the maximum accepted input size.
// Both fields are required.
type Options struct {
	Interval time.Duration
	MaxBytes int64
}

// Event reports a publication or a failed attempt. Version always refers
// to the last successfully published snapshot. Err is nil on publication.
type Event struct {
	Version uint64
	Err     error
}

// Live holds a versioned snapshot. Obtain it from [Watch] and do not copy it.
// Its methods are safe to call concurrently.
type Live[T any] struct {
	mu      sync.RWMutex
	value   T
	version uint64

	changes chan Event
	cancel  context.CancelFunc
	done    chan struct{}
}

// Watch reads and decodes path synchronously. Success establishes version 1
// without emitting an event. Failure returns an error and starts no goroutine.
//
// Subsequent content must match on two consecutive polls before decode runs.
// Each call to decode receives a private copy of the input. The returned T
// and everything reachable from it must remain immutable after publication.
//
// Watch reopens the path on every tick, following symlinks and replacements.
// Use a trusted path to a small regular file and a decoder that returns
// promptly. Cancel ctx or call [Live.Close] when finished.
func Watch[T any](ctx context.Context, path string, decode func([]byte) (T, error), opts Options) (*Live[T], error) {
	if opts.Interval <= 0 || opts.MaxBytes <= 0 {
		return nil, ErrInvalidOptions
	}
	if decode == nil {
		return nil, errors.New("stillfile: nil decoder")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	data, err := read(path, opts.MaxBytes)
	if err != nil {
		return nil, err
	}
	initial, err := decode(bytes.Clone(data))
	if err != nil {
		return nil, fmt.Errorf("stillfile: decode %q: %w", path, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	live := &Live[T]{
		value: initial, version: 1,
		changes: make(chan Event, 1),
		cancel:  cancel,
		done:    make(chan struct{}),
	}
	m := monitor[T]{
		live: live, path: path, decode: decode,
		maxBytes: opts.MaxBytes, accepted: data,
	}
	go m.run(ctx, opts.Interval)
	return live, nil
}

// Current returns the latest good value and its matching version. This is
// a shallow copy. Treat any shared maps, slices or pointers as read-only.
// The final value remains available after Close.
func (l *Live[T]) Current() (T, uint64) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.value, l.version
}

// Changes returns one shared channel with room for the latest event.
// A newer event replaces an unread one. Multiple readers compete for events.
// Use Current to obtain the authoritative snapshot. The channel closes when
// the watcher stops and may still hold one buffered event.
func (l *Live[T]) Changes() <-chan Event {
	return l.changes
}

// Close cancels polling and waits for the worker to finish. Repeated and
// concurrent calls are safe. An in-progress file read or decoder must
// return before Close can finish. Do not call Close from the decoder.
func (l *Live[T]) Close() {
	l.cancel()
	<-l.done
}

// All mutable fields in monitor belong exclusively to the worker.
type monitor[T any] struct {
	live     *Live[T]
	path     string
	decode   func([]byte) (T, error)
	maxBytes int64
	accepted []byte
	pending  []byte
	observed bool
}

func (m *monitor[T]) run(ctx context.Context, interval time.Duration) {
	defer close(m.live.done)
	defer close(m.live.changes)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			m.poll(ctx)
		}
	}
}

func (m *monitor[T]) poll(ctx context.Context) {
	data, err := read(m.path, m.maxBytes)
	if err != nil || bytes.Equal(data, m.accepted) {
		m.pending, m.observed = nil, false
		if err != nil && ctx.Err() == nil {
			m.live.report(err)
		}
		return
	}
	if !m.observed || !bytes.Equal(m.pending, data) {
		m.pending, m.observed = data, true
		return
	}

	// Start a fresh observation pair even after a failed decode.
	m.pending, m.observed = nil, false
	if ctx.Err() != nil {
		return
	}
	next, err := m.decode(bytes.Clone(data))
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		m.live.report(fmt.Errorf("stillfile: decode %q: %w", m.path, err))
		return
	}
	m.accepted = data
	m.live.mu.Lock()
	m.live.value = next
	m.live.version++
	m.live.mu.Unlock()
	m.live.report(nil)
}

func (l *Live[T]) report(err error) {
	l.mu.RLock()
	ev := Event{Version: l.version, Err: err}
	l.mu.RUnlock()

	select {
	case l.changes <- ev:
		return
	default:
	}
	// A consumer may already have drained the old event. Only this
	// goroutine sends, so after the drain there is always room.
	select {
	case <-l.changes:
	default:
	}
	l.changes <- ev
}

func read(path string, maxBytes int64) ([]byte, error) {
	// In particular, avoid opening a named pipe and waiting for a writer.
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("stillfile: %q: %w", path, ErrNotRegular)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	limit := maxBytes
	if limit < math.MaxInt64 {
		limit++ // One extra byte distinguishes an exact fit from overflow.
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	closeErr := f.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("stillfile: %q: %w (%d bytes)", path, ErrTooLarge, maxBytes)
	}
	return b, nil
}
