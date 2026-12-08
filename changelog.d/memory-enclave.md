### Fixed

- **memory-enclave**: A refused munmap in release's fallback after a denied mprotect is now a `*LockedMemoryError` in the `CleanupError` (matching `ErrLockedMemoryUnavailable`), like every other refused release.
