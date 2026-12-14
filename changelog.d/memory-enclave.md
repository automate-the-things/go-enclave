### Changed

- **memory-enclave**: The root module now requires `golang.org/x/sys` v0.51.0.

### Fixed

- **memory-enclave**: When `NewMemory`, `NewMemoryCopy` or `Allocator.New` cannot freeze the copy and the host also refuses munlock, the pages are now unmapped (dropping the lock and refunding the `Allocator` charge) instead of staying held on the `WipeAll` ledger for as long as munlock is refused.
- **memory-enclave**: `WithBytes(nil)` on a destroyed memory enclave now returns `ErrEnclaveDestroyed`, as for any other call after Destroy, instead of `ErrNilFunc`.
- **memory-enclave**: `NewMemory` now refuses a read-only source, such as a frozen enclave's view inside its `WithBytes`, with `ErrSourceReadOnly` and leaves it as it was, instead of crashing the process on the wipe.
