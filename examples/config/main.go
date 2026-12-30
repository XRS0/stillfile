// Feed samples from a simulated configuration store to the same stability
// logic that the file watcher uses. No sleeps, files or network required.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/XRS0/stillfile"
)

type Config struct {
	Workers int `json:"workers"`
}

func run() error {
	decode := stillfile.JSON(func(c Config) error {
		if c.Workers < 1 || c.Workers > 32 {
			return errors.New("workers must be between 1 and 32")
		}
		return nil
	})
	o, err := stillfile.NewObserver([]byte(`{"workers":4}`), decode, 1024)
	if err != nil {
		return err
	}
	for _, input := range []string{
		`{"workers":`, `{"workers":0}`, `{"workers":0}`,
		`{"workers":8}`, `{"workers":8}`,
	} {
		changed, err := o.Observe([]byte(input))
		state := "hold"
		if err != nil {
			state = "reject: " + err.Error()
		} else if changed {
			state = "publish"
		}
		c, v := o.Current()
		fmt.Printf("%-14s  v%d  workers=%d  %s\n", input, v, c.Workers, state)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
