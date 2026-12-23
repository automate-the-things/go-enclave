# Sealing — AEAD and KEK derivation parameters (row enclave-aead-parameters)

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-23
> Conflicts with this document are defects. Fix them here first.

## Scope

The sealing AEAD and KEK derivation recorded in every sealed blob.

## Acceptance

The sealing AEAD and the KEK derivation are recorded identifiers in each sealed blob's header (defaults AES-256-GCM, HKDF-SHA-256), chosen from the allowed set (AES-256-GCM, ChaCha20-Poly1305 outside FIPS; HKDF-SHA-256/384/512), and an unsealed blob names what opened it. Acceptance: a blob sealed with ChaCha20-Poly1305 and HKDF-SHA-384 unseals after restart; a blob without the header unseals as today.

## Design

- **Header.** Envelope version 3 (`sealedVersionV3`) carries three bytes,
  version || AEAD identifier || KEK derivation identifier, and binds them
  into the AAD ahead of the wrapped-key blob. It extends the
  [envelope version](engineering.md#envelope-version) and changes no byte of
  [contract v1](engineering.md#blob-contract-v1). Every new seal writes it.
- **Identifiers** ([engineering.md](engineering.md#sealing-parameters)):
  `SealingAEAD` 1 = AES-256-GCM, 2 = ChaCha20-Poly1305; `KEKDerivation`
  0 = none (`ModePerOperation`), 1 = HKDF-SHA-256, 2 = HKDF-SHA-384,
  3 = HKDF-SHA-512. Every other value is outside the allowed set. The
  exported constants are `AEADAES256GCM`, `AEADChaCha20Poly1305`,
  `KEKDerivationNone`, `KEKDerivationHKDFSHA256`, `KEKDerivationHKDFSHA384`
  and `KEKDerivationHKDFSHA512`.
- **Choice.** `WithAEAD` and `WithKEKDerivation`, defaults AES-256-GCM and
  HKDF-SHA-256. The KEK derivation is the HKDF hash of a `ModeRootKey`
  sealer's wrapping key. `WithKEKDerivation` on a `ModePerOperation` sealer,
  which derives no KEK, is refused with `ErrInvalidSealerOption`.
- **Headerless envelopes** (versions 0 and 2) open with AES-256-GCM and,
  under `ModeRootKey`, HKDF-SHA-256 (no KEK derivation under
  `ModePerOperation`), exactly as before; that is this row's acceptance.
- **Reporting.** `Sealed.Parameters()` returns a `SealingParameters`
  (fields `AEAD` and `KEKDerivation`) naming the AEAD and KEK derivation
  that open the value.
- **Refusals.** Outside the allowed set: `ErrUnsupportedAlgorithm`. An
  allowed algorithm this build does not provide: `ErrAlgorithmUnavailable`.
  Both are an `*AlgorithmError`, refused before any key is touched.

## Status of ChaCha20-Poly1305

Not provided in this build. The standard library exports no
ChaCha20-Poly1305, and the root module depends only on `golang.org/x/sys`;
the source of the implementation awaits a decision. Until then its
identifier is reserved, and sealing and opening refuse it with
`ErrAlgorithmUnavailable`. Under FIPS 140 mode it stays refused once it is
provided, since it is not an approved algorithm. The row's acceptance for
ChaCha20-Poly1305 + HKDF-SHA-384 waits on it; AES-256-GCM with each HKDF
hash opens after a rebuilt sealer today (`aead_parameters_test.go`).
