package stillfile

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
)

// Observer accepts byte samples supplied by the caller. It applies the same
// two-matching-reads policy as [Watch], without a timer or filesystem.
// Create one with [NewObserver] and do not copy it. Its methods are safe for
// concurrent use. Observe and Reset serialize with each other, while Current
// remains available during decoding.
type Observer[T any] struct {
	writer   sync.Mutex
	decode   func([]byte) (T, error)
	maxBytes int64
	accepted []byte
	pending  []byte
	observed bool

	mu      sync.RWMutex
	value   T
	version uint64
}

// NewObserver decodes the initial sample immediately and starts at version 1.
// maxBytes must be positive. The decoder owns its private input copy. Treat
// the returned value and anything reachable from it as immutable.
func NewObserver[T any](initial []byte, decode func([]byte) (T, error), maxBytes int64) (*Observer[T], error) {
	if maxBytes <= 0 {
		return nil, ErrInvalidOptions
	}
	if decode == nil {
		return nil, errNoDecoder
	}
	if int64(len(initial)) > maxBytes {
		return nil, ErrTooLarge
	}
	value, err := decode(bytes.Clone(initial))
	if err != nil {
		return nil, err
	}
	return &Observer[T]{decode: decode, maxBytes: maxBytes, accepted: bytes.Clone(initial), value: value, version: 1}, nil
}

var errNoDecoder = errors.New("stillfile: nil decoder")

// Current returns a shallow copy of the last accepted snapshot and its version.
func (o *Observer[T]) Current() (T, uint64) {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.value, o.version
}

// Reset discards a pending observation without changing the last good value.
// Call it after an upstream read fails, so samples separated by an error
// cannot count as a matching pair.
func (o *Observer[T]) Reset() {
	o.writer.Lock()
	defer o.writer.Unlock()
	o.clear()
}

func (o *Observer[T]) clear() {
	o.pending = nil
	o.observed = false
}

// Observe submits one complete sample. The caller may reuse the buffer on
// return. A new snapshot is published only on a second consecutive identical
// sample whose bytes differ from the last accepted bytes and pass decoding.
// The changed result is true only on publication. Too-large samples and
// decode errors reset the pair while preserving the previous version.
// A decoder may call Current but must not call Observe or Reset recursively.
func (o *Observer[T]) Observe(data []byte) (changed bool, err error) {
	return o.observe(context.Background(), data)
}

func (o *Observer[T]) observe(ctx context.Context, data []byte) (bool, error) {
	o.writer.Lock()
	defer o.writer.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if int64(len(data)) > o.maxBytes {
		o.clear()
		return false, fmt.Errorf("%w: %d bytes, limit %d", ErrTooLarge, len(data), o.maxBytes)
	}
	if bytes.Equal(data, o.accepted) {
		o.clear()
		return false, nil
	}
	if !o.observed || !bytes.Equal(data, o.pending) {
		o.pending = bytes.Clone(data)
		o.observed = true
		return false, nil
	}

	// Keep the first sample, already owned by us. The application may keep
	// or modify its private copy of the second, even after decode returns.
	next := o.pending
	o.clear()
	value, err := o.decode(bytes.Clone(data))
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	o.accepted = next
	o.mu.Lock()
	o.value = value
	o.version++
	o.mu.Unlock()
	return true, nil
}
