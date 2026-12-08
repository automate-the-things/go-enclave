### Changed

- **backend-conformance**: `backendtest.TestBackend` now checks that a Sweeper's `Sweep` under a nil or ended context does not wait on a handle with an open borrow and counts it held.
