### Fixed

- **keyprotector-providers**: `backends/armtrustzone`: `KeyProtector.Unprotect` opens every blob `KeyProtector.Protect` returns, for keys of up to 8192 bytes. A key whose blob was larger than 4096 bytes sealed without an error and could not be opened again.
- **keyprotector-providers**: `backends/tpm`: `KeyProtector.Protect` and `KeyProtector.Unprotect` treat a nil ctx as one that never ends instead of panicking, as the other providers do.
