### Removed

- **sealing**: the `backends/tpm` module (the TPM 2.0 `KeyProtector`) and the arm-trustzone `KeyProtector` are removed; both providers move to go-xkms. The arm-trustzone memory backend stays.

### Fixed

- **sealing**: `NewSealed`, `NewSealedFrom`, `Sealer.Seal`, `Sealer.SealFrom`, `Sealed.Open`, `Sealed.OpenIn` and the `SoftwareProvider`'s `Protect`, `Unprotect` and `UnsealRoot` treat a nil ctx as one that never ends instead of panicking. `NewSealed` given a nil ctx now wipes its source as on every other path.
- **sealing**: `Sealer.SealFrom` and `NewSealedFrom` now refuse with `ErrEmptyEnclave` a source whose `WithBytes` lends an empty view or never calls its function, instead of returning a `Sealed` that cannot be opened.
- **sealing**: sealing or opening under a device-held key whose AEAD reports a negative `NonceSize` or `Overhead`, or an `Overhead` that overflows the buffer size, returns a `*CapabilityError` for `CapabilityAEAD` instead of panicking.
