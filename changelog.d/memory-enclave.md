### Changed

- **memory-enclave**: Every module now requires Go 1.27.5 or later (was 1.27.4), for CVE-2026-97044, CVE-2026-97048, CVE-2026-97049, CVE-2026-97050 and CVE-2026-97053 in the go1.27.4 standard library.
- **memory-enclave**: The root module now requires `golang.org/x/sys` v0.51.0.

### Fixed

- **memory-enclave**: When `NewMemory`, `NewMemoryCopy` or `Allocator.New` cannot freeze the copy and the host also refuses munlock, the pages are now unmapped (dropping the lock and refunding the `Allocator` charge), unless munmap is refused too, instead of staying held on the `WipeAll` ledger for as long as munlock is refused.
- **memory-enclave**: `WithBytes(nil)` on a destroyed memory enclave now returns `ErrEnclaveDestroyed`, as it does with a non-nil function, instead of `ErrNilFunc`.
- **memory-enclave**: `NewMemory` now refuses a read-only source, such as a frozen enclave's view inside its `WithBytes`, with `ErrSourceReadOnly` and leaves it as it was, instead of crashing the process on the wipe.
