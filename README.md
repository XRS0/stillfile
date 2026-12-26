![A watcher keeps a valid configuration through a broken replacement](assets/cover.webp)

# stillfile

**Reload a small file without losing the last good value.** A typed snapshot stays available while your editor replaces the file, the path disappears or the new bytes fail validation.

![Broken JSON leaves version 1 in place, then two matching reads publish version 2](assets/example.svg)

[Install](#install) · [Watch a JSON file](#watch-a-json-file) · [Events](#events) · [Go reference](https://pkg.go.dev/github.com/XRS0/stillfile)

## Install

Go 1.23 or later. Uses only the standard library.

```sh
go get github.com/XRS0/stillfile@v0.1.0
```

## Watch a JSON file

Start with `{"color":"blue"}` in `theme.json`. The first value is ready when `Watch` returns.

```go
package main

import (
    "context"
    "encoding/json"
    "fmt"
    "log"
    "time"

    "github.com/XRS0/stillfile"
)

type Theme struct {
    Color string `json:"color"`
}

func decode(b []byte) (Theme, error) {
    var theme Theme
    if err := json.Unmarshal(b, &theme); err != nil {
        return Theme{}, err
    }
    if theme.Color == "" {
        return Theme{}, fmt.Errorf("missing color")
    }
    return theme, nil
}

func main() {
    cfg, err := stillfile.Watch(context.Background(), "theme.json", decode,
        stillfile.Options{Interval: 250 * time.Millisecond, MaxBytes: 64 << 10})
    if err != nil {
        log.Fatal(err)
    }
    defer cfg.Close()

    show := func() {
        theme, version := cfg.Current()
        fmt.Printf("v%d %s\n", version, theme.Color)
    }
    show()
    for event := range cfg.Changes() {
        if event.Err != nil {
            log.Printf("keeping v%d: %v", event.Version, event.Err)
            continue
        }
        show()
    }
}
```

| File contents | After two matching polls | `Current()` |
| --- | --- | --- |
| `{"color":"blue"}` | Initial read succeeds immediately | blue · v1 |
| `{"color":` | Decoder reports an error | blue · v1 |
| `{"color":"green"}` | New snapshot published | green · v2 |
| `{"color":"green"}` | Same bytes, no event | green · v2 |

## Events

`Current()` returns the value and version together under a read lock. Treat the returned value and any maps, pointers or slices it contains as **immutable**. Copy before modifying it. Your decoder gets a private copy of the input bytes.

`Changes()` exposes one shared channel. Each publication sends an `Event{Version: n}`. Failures send the last good version and an error. Initial loading emits no event. A newer event replaces an unread one, and multiple consumers compete for events. Call `Current()` for the latest value, even if an event you received names an earlier version.

`Close()` stops polling and waits for the worker. Calling it more than once is safe. Canceling the parent context also stops the worker. The channel closes after shutdown and can still contain a final event. The last snapshot remains readable.

## Failure behavior

- Invalid options, missing files and decoder errors at startup return immediately. No background worker starts.
- Each poll reopens the path. Atomic replacements are visible even when the file's name stays the same. A failed read clears the pending observation.
- A failed decode leaves the previous version intact. Persistent read failures can emit an error on every tick. Invalid content is retried after another pair of identical polls.
- `errors.Is` identifies `stillfile.ErrInvalidOptions`, `stillfile.ErrTooLarge`, `stillfile.ErrNotRegular` and filesystem errors such as `fs.ErrNotExist`. Decoder errors are wrapped.

## Scope

Use a trusted path to a small, local regular file. Both options must be positive. The worker reads up to `MaxBytes + 1` bytes per tick and follows symlinks. Versions track accepted byte changes, including whitespace. Two matching reads can miss short-lived edits or accept a partially written file if it already passes your decoder. Validate required fields in the decoder.

Polling and decoding share one goroutine. Slow reads or a blocked decoder delay updates and shutdown. Avoid calling `Close` inside the decoder. For a history of filesystem operations or watching entire directory trees, use a filesystem event library.

[Runnable example](example_test.go) · [Implementation](stillfile.go)
