### Added

- **sealing**: Every sealed value now records its AEAD and KEK derivation in its envelope header, chosen with `WithAEAD` (AES-256-GCM) and `WithKEKDerivation` (HKDF-SHA-256, -384 or -512), and `Sealed.Parameters` reports what opens it; values sealed without the header open as before. AES-256-GCM is the only AEAD; the reserved ChaCha20-Poly1305 identifier is refused with `ErrAlgorithmUnavailable`.
