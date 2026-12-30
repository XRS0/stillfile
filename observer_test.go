package stillfile_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/XRS0/stillfile"
)

func TestStrictJSON(t *testing.T) {
	type Config struct {
		Workers int `json:"workers"`
	}
	invalid := errors.New("workers outside allowed range")
	validated := 0
	decode := stillfile.JSON(func(c Config) error {
		validated++
		if c.Workers < 1 || c.Workers > 32 {
			return invalid
		}
		return nil
	})
	for _, tc := range []struct {
		src   string
		cause error
	}{
		{" null \n", stillfile.ErrNullJSON},
		{`{"workers":4} {}`, stillfile.ErrTrailingJSON},
		{`{"workers":4} invalid`, nil},
		{`{"workers":"4"}`, nil},
		{`{"workers":4,"typo":1}`, nil},
		{`{"workers":`, nil},
		{`{}`, invalid},
		{`{"workers":100}`, invalid},
	} {
		c, err := decode([]byte(tc.src))
		if c != (Config{}) || err == nil || tc.cause != nil && !errors.Is(err, tc.cause) {
			t.Errorf("%s: got %+v, %v", tc.src, c, err)
		}
	}
	c, err := decode([]byte("{\"workers\":8}\n"))
	if err != nil || c.Workers != 8 || validated != 3 {
		t.Errorf("valid input: %+v %v, validated %d times", c, err, validated)
	}
	_, err = stillfile.JSON[int](nil)([]byte(`"2"`))
	var wrong *json.UnmarshalTypeError
	if !errors.As(err, &wrong) {
		t.Errorf("want type error, got %v", err)
	}
}

func TestObserverCopiesInput(t *testing.T) {
	initial := []byte("1")
	decode := func(b []byte) (int, error) {
		n, err := strconv.Atoi(string(b))
		b[0] = '!'
		return n, err
	}
	o, err := stillfile.NewObserver(initial, decode, 1)
	if err != nil {
		t.Fatal(err)
	}
	initial[0] = '2'
	if changed, err := o.Observe(initial); changed || err != nil {
		t.Fatal(changed, err)
	}
	initial[0] = '3'
	if changed, err := o.Observe(initial); changed || err != nil {
		t.Fatal(changed, err)
	}
	if changed, err := o.Observe(initial); !changed || err != nil {
		t.Fatal(changed, err)
	}
	initial[0] = '4'
	for range 2 {
		if changed, err := o.Observe([]byte("3")); changed || err != nil {
			t.Fatal(changed, err)
		}
	}
	if v, n := o.Current(); v != 3 || n != 2 {
		t.Fatalf("got %d v%d", v, n)
	}
}

func TestResetBreaksPendingPair(t *testing.T) {
	o, err := stillfile.NewObserver([]byte("1"), stillfile.JSON[int](nil), 1)
	if err != nil {
		t.Fatal(err)
	}
	step := func(input string, change bool, cause error) {
		t.Helper()
		changed, err := o.Observe([]byte(input))
		if changed != change || !errors.Is(err, cause) {
			t.Fatalf("observe %q: %v %v", input, changed, err)
		}
	}
	step("2", false, nil)
	o.Reset()
	step("2", false, nil)
	step("33", false, stillfile.ErrTooLarge)
	step("2", false, nil)
	step("1", false, nil)
	step("2", false, nil)
	if v, n := o.Current(); v != 1 || n != 1 {
		t.Fatalf("got %d v%d", v, n)
	}
	step("2", true, nil)
	if v, n := o.Current(); v != 2 || n != 2 {
		t.Fatalf("got %d v%d", v, n)
	}
}

func TestObserverConstructor(t *testing.T) {
	decode := stillfile.JSON[int](nil)
	if _, err := stillfile.NewObserver([]byte("1"), decode, 0); !errors.Is(err, stillfile.ErrInvalidOptions) {
		t.Fatal(err)
	}
	if _, err := stillfile.NewObserver([]byte("12"), decode, 1); !errors.Is(err, stillfile.ErrTooLarge) {
		t.Fatal(err)
	}
	if _, err := stillfile.NewObserver([]byte("null"), decode, 4); !errors.Is(err, stillfile.ErrNullJSON) {
		t.Fatal(err)
	}
	if _, err := stillfile.NewObserver[int](nil, nil, 1); err == nil {
		t.Fatal("no decoder")
	}
}

func TestOldValueDuringDecode(t *testing.T) {
	started := make(chan struct{})
	resume := make(chan struct{})
	o, err := stillfile.NewObserver([]byte("1"), func(b []byte) (int, error) {
		if string(b) == "2" {
			close(started)
			<-resume
		}
		return strconv.Atoi(string(b))
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.Observe([]byte("2")); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := o.Observe([]byte("2")); done <- err }()
	<-started
	v, n := o.Current()
	close(resume)
	if v != 1 || n != 1 {
		t.Errorf("read during decode: %d v%d", v, n)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if v, n := o.Current(); v != 2 || n != 2 {
		t.Errorf("updated: %d v%d", v, n)
	}
}

func ExampleNewObserver() {
	o, err := stillfile.NewObserver([]byte("4"), stillfile.JSON[int](nil), 64)
	if err != nil {
		panic(err)
	}
	for _, sample := range []string{"6", "8", "8"} {
		changed, err := o.Observe([]byte(sample))
		if err != nil {
			panic(err)
		}
		current, version := o.Current()
		fmt.Printf("v%d workers=%d published=%v\n", version, current, changed)
	}
	// Output:
	// v1 workers=4 published=false
	// v1 workers=4 published=false
	// v2 workers=8 published=true
}
