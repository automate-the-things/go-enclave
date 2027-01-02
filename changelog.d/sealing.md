### Added

- **sealing**: Every sealed value now records its AEAD and KEK derivation in its envelope header, chosen with `WithAEAD` (AES-256-GCM) and `WithKEKDerivation` (HKDF-SHA-256, -384 or -512), and `Sealed.Parameters` reports what opens it; values sealed without the header open as before. ChaCha20-Poly1305 has an identifier but is refused with `ErrAlgorithmUnavailable` in this build.
