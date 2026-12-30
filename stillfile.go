// Package stillfile watches small regular files or caller-supplied byte samples.
// Readers keep the last valid snapshot while a replacement is incomplete,
// missing, too large or rejected by the application's decoder.
package stillfile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"time"
)

var (
	// ErrInvalidOptions means a required interval or size limit was not positive.
	ErrInvalidOptions = errors.New("stillfile: required size limits and polling intervals must be positive")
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
	observer *Observer[T]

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
		return nil, errNoDecoder
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	data, err := read(path, opts.MaxBytes)
	if err != nil {
		return nil, err
	}
	observer, err := NewObserver(data, decode, opts.MaxBytes)
	if err != nil {
		return nil, fmt.Errorf("stillfile: decode %q: %w", path, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(ctx)
	live := &Live[T]{
		observer: observer,
		changes:  make(chan Event, 1),
		cancel:   cancel,
		done:     make(chan struct{}),
	}
	m := monitor[T]{live: live, path: path}
	go m.run(ctx, opts.Interval)
	return live, nil
}

// Current returns the latest good value and its matching version. This is
// a shallow copy. Treat any shared maps, slices or pointers as read-only.
// The final value remains available after Close.
func (l *Live[T]) Current() (T, uint64) {
	return l.observer.Current()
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

type monitor[T any] struct {
	live *Live[T]
	path string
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
	o := m.live.observer
	data, err := read(m.path, o.maxBytes)
	if err != nil {
		o.Reset()
		if ctx.Err() == nil {
			m.live.report(err)
		}
		return
	}
	changed, err := o.observe(ctx, data)
	if err != nil && ctx.Err() == nil {
		m.live.report(fmt.Errorf("stillfile: decode %q: %w", m.path, err))
	} else if changed {
		m.live.report(nil)
	}
}

func (l *Live[T]) report(err error) {
	_, version := l.Current()
	ev := Event{Version: version, Err: err}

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
