### Fixed

- **backend-conformance**: `TestBackend` reports a panic in `WithBytes` or `Sweep` while a borrow is open as a "panic safety" finding instead of ending the test process.
