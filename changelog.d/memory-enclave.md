### Fixed

- **memory-enclave**: A refused munmap in release's fallback after a denied mprotect is now a `*LockedMemoryError` in the `CleanupError` (matching `ErrLockedMemoryUnavailable`), like every other refused release.
- **memory-enclave**: `NewMemory` now refuses a read-only source, such as a frozen enclave's view inside its `WithBytes`, with `ErrSourceReadOnly` and leaves it as it was, instead of crashing the process on the wipe.
