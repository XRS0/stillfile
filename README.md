[![stillfile — A lighthouse shines through a towering wave under an aurora](assets/cover.webp)](https://xrs0.github.io/stillfile/)

<h3 align="center">Keep the last good configuration live.</h3>

<p align="center"><strong><a href="https://xrs0.github.io/stillfile/">Try in browser</a></strong> &nbsp; · &nbsp; <a href="https://github.com/XRS0/stillfile/releases/download/v0.2.0/stillfile.html">Offline HTML</a> &nbsp; · &nbsp; <a href="#install">Install</a> &nbsp; · &nbsp; <a href="examples/config/main.go">Go example</a> &nbsp; · &nbsp; <a href="https://pkg.go.dev/github.com/XRS0/stillfile">Go reference</a> &nbsp; · &nbsp; <a href="https://github.com/XRS0/stillfile/releases/tag/v0.2.0">v0.2.0</a></p>

A file can disappear, contain half a JSON document or fail validation during a save. Readers keep the last valid snapshot until the replacement settles.

[![Two reads reject 96 workers and preserve version one. Two valid reads publish eight workers as version two.](assets/preview.gif)](https://xrs0.github.io/stillfile/)

**[Try a rejected update](https://xrs0.github.io/stillfile/)** · Select **Invalid value** and choose **Read once** twice. The service keeps its original worker count. Switch to **Valid edit** and read twice to publish the next version. **File missing** breaks a pending pair of reads.

The [playground](playground/) runs this Go library in your browser through WebAssembly. Inputs stay in the tab.

<details>
<summary>How a partial write affects the live version</summary>

![Broken JSON leaves version 1 in place, then two matching reads publish version 2](assets/example.svg)

</details>

## Install

Go 1.23 or later. Uses only the standard library.

```sh
go get github.com/XRS0/stillfile@v0.2.0
```

## Try a broken update

Run the [configuration example](examples/config/main.go) from a checkout. It sends a partial write, an invalid worker count and a valid replacement to the same decision logic used by the file watcher.

```sh
go run ./examples/config
```

```text
{"workers":     v1  workers=4  hold
{"workers":0}   v1  workers=4  hold
{"workers":0}   v1  workers=4  reject: workers must be between 1 and 32
{"workers":8}   v1  workers=4  hold
{"workers":8}   v2  workers=8  publish
```

The incomplete write never reaches the decoder. Two copies of the invalid document trigger validation while readers continue to see four workers.

## Watch a JSON file

Start with `{"color":"blue"}` in `theme.json`. The first value is ready when `Watch` returns.

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    "github.com/XRS0/stillfile"
)

type Theme struct {
    Color string `json:"color"`
}

func main() {
    decode := stillfile.JSON(func(theme Theme) error {
        if theme.Color == "" {
            return fmt.Errorf("missing color")
        }
        return nil
    })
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

## Validate a document

`JSON[T](validate)` returns a decoder you can pass directly to either `Watch` or `NewObserver`. Choose `stillfile.JSON[Theme](nil)` if decoding alone is enough. A custom `func([]byte) (T, error)` still works for plain text and other formats.

| Input | Result for `Theme` |
| --- | --- |
| `{"color":"blue"}` | A fresh value |
| `{"colour":"blue"}` | Unknown struct field |
| `{}` | The validator sees a zero value and rejects the missing color |
| `null` | `ErrNullJSON` |
| `{} {}` | `ErrTrailingJSON` |
| Truncated or ill-typed input | An error from `encoding/json` |

The decoder asks `encoding/json` to reject unknown struct fields. Its usual rules still apply to duplicate keys, case-insensitive field matching, maps and custom unmarshaling. Validators run only after a single complete non-null value has decoded.

## Feed your own samples

Use `NewObserver` when a configuration service, editor or another process supplies the bytes. It starts no goroutines and holds no files. Each call accepts a **complete snapshot**. Assemble streaming fragments before passing them to `Observe`.

```go
observer, err := stillfile.NewObserver([]byte("4"), stillfile.JSON[int](nil), 64)
if err != nil {
    return err
}
for _, sample := range []string{"6", "8", "8"} {
    changed, err := observer.Observe([]byte(sample))
    if err != nil {
        return err
    }
    current, version := observer.Current()
    fmt.Printf("v%d workers=%d published=%v\n", version, current, changed)
}
```

```text
v1 workers=4 published=false
v1 workers=4 published=false
v2 workers=8 published=true
```

- `NewObserver` decodes immediately. A zero or negative byte limit returns `ErrInvalidOptions`.
- `Observe` holds a new sample until it sees the same bytes again. Returning to the accepted bytes clears any pending update. Oversized input returns `ErrTooLarge` immediately. Both size and decode errors break the pair.
- Call `Reset()` after an upstream read failure to discard a pending observation. The accepted version stays available. A zero-length sample is a real input.
- The observer copies any bytes it retains. Reusing an input buffer after the call returns is safe. Writes serialize, and `Current()` can read the previous version while a new one decodes. Feed samples in source order. The decoder must avoid re-entering `Observe` or `Reset`.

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

[File replacement example](example_test.go) · [Observer](observer.go) · [JSON decoder](json.go) · [File watcher](stillfile.go)
