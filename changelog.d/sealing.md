### Fixed

- **sealing**: `NewSealed`, `NewSealedFrom`, `Sealer.Seal`, `Sealer.SealFrom`, `Sealed.Open`, `Sealed.OpenIn` and the `SoftwareProvider`'s `Protect`, `Unprotect` and `UnsealRoot` treat a nil ctx as one that never ends instead of panicking. `NewSealed` given a nil ctx now wipes its source as on every other path.
- **sealing**: sealing or opening under a device-held key whose AEAD reports a negative `NonceSize` or `Overhead`, or an `Overhead` that overflows the buffer size, returns a `*CapabilityError` for `CapabilityAEAD` instead of panicking.
