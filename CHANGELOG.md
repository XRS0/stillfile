# Release notes

## [v0.2.0](https://github.com/XRS0/stillfile/releases/tag/v0.2.0) · Validated reloads and in-memory observation

- Feed samples from your own event loop into `NewObserver` and read the current value and version with `Current`.
- Use `JSON[T]` with a validation function to reject values that decode successfully but violate your rules.
- Call `Reset` after a missed read to break a pending pair of observations while retaining the live snapshot.

[Try in browser](https://xrs0.github.io/stillfile/) · [All releases](https://github.com/XRS0/stillfile/releases)
