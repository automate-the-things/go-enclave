### Fixed

- **locked-memory-budget**: `Allocator.New` and `Allocator.Import` now refuse a read-only source, such as a frozen enclave's view inside its `WithBytes`, with `ErrSourceReadOnly` and leave it as it was, instead of crashing the process on the wipe.
