package stillfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// ErrNullJSON means that [JSON] received a top-level null.
var ErrNullJSON = errors.New("stillfile: top-level JSON null")

// ErrTrailingJSON means that [JSON] received multiple top-level values.
var ErrTrailingJSON = errors.New("stillfile: multiple JSON values")

// JSON constructs a decoder for [Watch] or [NewObserver]. It requires one
// non-null JSON value and requests unknown-field rejection for structs.
// Each attempt starts with a fresh T. Missing fields take their zero values.
// An optional validator runs after decoding and may reject the candidate.
// Name matching, duplicate keys and custom unmarshaling follow encoding/json.
func JSON[T any](validate func(T) error) func([]byte) (T, error) {
	return func(data []byte) (T, error) {
		var value, zero T
		if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
			return zero, ErrNullJSON
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&value); err != nil {
			return zero, err
		}
		var extra json.RawMessage
		if err := dec.Decode(&extra); err != io.EOF {
			if err == nil {
				return zero, ErrTrailingJSON
			}
			return zero, err
		}
		if validate != nil {
			if err := validate(value); err != nil {
				return zero, err
			}
		}
		return value, nil
	}
}
