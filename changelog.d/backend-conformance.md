### Changed

- **backend-conformance**: `backendtest.TestBackend` now checks that a Sweeper's `Sweep` under a nil or ended context does not wait on a handle with an open borrow and counts it held.

### Fixed

- **backend-conformance**: `backendtest`'s Importer check no longer fails a backend that refuses, with a `*CapabilityError` naming `CapabilityImport`, a purpose it holds no import case for: the canceled-context probe imports under the first claimed import case, and the short AES-256-GCM key probe imports under a claimed AES-256-GCM case, or, when none is claimed, also accepts that `*CapabilityError`.
