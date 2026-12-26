package stillfile_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/XRS0/stillfile"
)

func ExampleWatch() {
	dir, err := os.MkdirTemp("", "stillfile-example-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "config.json")
	replace := func(contents string) {
		tmp := filepath.Join(dir, "next.json")
		if err := os.WriteFile(tmp, []byte(contents), 0600); err != nil {
			panic(err)
		}
		if err := os.Rename(tmp, path); err != nil {
			panic(err)
		}
	}
	replace(`{"color":"blue"}`)

	type Config struct {
		Color string `json:"color"`
	}
	decode := func(data []byte) (Config, error) {
		var c Config
		err := json.Unmarshal(data, &c)
		return c, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cfg, err := stillfile.Watch(ctx, path, decode, stillfile.Options{
		Interval: 10 * time.Millisecond,
		MaxBytes: 4096,
	})
	if err != nil {
		panic(err)
	}
	defer cfg.Close()

	show := func() {
		c, version := cfg.Current()
		fmt.Printf("v%d %s\n", version, c.Color)
	}
	show()
	replace(`{"color":`)
	event, ok := <-cfg.Changes()
	if !ok || event.Err == nil {
		panic("expected a decode error")
	}
	show()
	replace(`{"color":"green"}`)
	for event := range cfg.Changes() {
		if event.Err == nil {
			show()
			break
		}
	}
	replace(`{"color":"green"}`)
	cfg.Close()
	show()
	// Output:
	// v1 blue
	// v1 blue
	// v2 green
	// v2 green
}
