### Fixed

- **memory-enclave**: A refused munmap in release's fallback after a denied mprotect is now a `*LockedMemoryError` in the `CleanupError` (matching `ErrLockedMemoryUnavailable`), like every other refused release.
- **memory-enclave**: `WithBytes(nil)` on a destroyed memory enclave now returns `ErrEnclaveDestroyed`, as for any other call after Destroy, instead of `ErrNilFunc`.
