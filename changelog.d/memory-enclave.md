### Fixed

- **memory-enclave**: A refused munmap in release's fallback after a denied mprotect is now a `*LockedMemoryError` in the `CleanupError` (matching `ErrLockedMemoryUnavailable`), like every other refused release.
- **memory-enclave**: When `NewMemory`, `NewMemoryCopy` or `Allocator.New` cannot freeze the copy and the host also refuses munlock, the pages are now unmapped (dropping the lock and refunding the `Allocator` charge) instead of staying held on the `WipeAll` ledger for as long as munlock is refused.
