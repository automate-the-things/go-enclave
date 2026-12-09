### Fixed

- **keyprotector-providers**: `backends/tpm`: `KeyProtector.Protect` and `KeyProtector.Unprotect` treat a nil ctx as one that never ends instead of panicking, as the other providers do.
