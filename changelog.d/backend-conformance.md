### Fixed

- **backend-conformance**: `TestBackend` reports a panic in `WithBytes` or `Sweep` while a borrow is open as a "panic safety" finding instead of ending the test process.
- **backend-conformance**: `TestBackend` reports a `WithBytes` view whose length is not `Size` as a "residue" finding with both lengths, and still sweeps the cases after it. ([#746](https://github.com/jeremyhahn/go-enclave/issues/746))
