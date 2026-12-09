### Fixed

- **memory-enclave**: `WithBytes(nil)` on a destroyed memory enclave now returns `ErrEnclaveDestroyed`, as for any other call after Destroy, instead of `ErrNilFunc`.
