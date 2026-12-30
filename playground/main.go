//go:build js && wasm

// A deterministic demonstration. One user action supplies exactly one poll.
package main

import (
	"encoding/json"
	"errors"
	"github.com/XRS0/stillfile"
	"syscall/js"
)

type config struct {
	Region  string `json:"region"`
	Workers int    `json:"workers"`
}
type result struct {
	Value   config `json:"value"`
	Version uint64 `json:"version"`
	State   string `json:"state"`
	Info    string `json:"info"`
}

func validate(c config) error {
	if c.Workers < 1 || c.Workers > 64 {
		return errors.New("workers must be between 1 and 64")
	}
	if c.Region == "" {
		return errors.New("region cannot be empty")
	}
	return nil
}
func main() {
	const initial = `{"region":"west","workers":4}`
	decoder := stillfile.JSON[config](validate)
	var live *stillfile.Observer[config]
	accepted := initial
	js.Global().Set("runExample", js.FuncOf(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 {
			return `{"error":"Missing input."}`
		}
		mode, raw := args[0].String(), args[1].String()
		var r result
		switch {
		case mode == "reset" || live == nil:
			var err error
			live, err = stillfile.NewObserver([]byte(initial), decoder, 1024)
			if err != nil {
				return `{"error":"Could not initialize the observer."}`
			}
			accepted = initial
			r.State = "Ready"
			r.Info = "The initial configuration is live."
		case mode == "missing":
			live.Reset()
			r.State = "Missing"
			r.Info = "Read interrupted. The pending pair was cleared."
		default:
			changed, err := live.Observe([]byte(raw))
			switch {
			case err != nil:
				r.State = "Rejected"
				r.Info = err.Error()
			case changed:
				r.State = "Published"
				r.Info = "Two matching reads passed validation."
				accepted = raw
			case raw == accepted:
				r.State = "Unchanged"
				r.Info = "These bytes are already live."
			default:
				r.State = "Pending"
				r.Info = "Read the same bytes once more to validate them."
			}
		}
		r.Value, r.Version = live.Current()
		data, _ := json.Marshal(r)
		return string(data)
	}))
	select {}
}
