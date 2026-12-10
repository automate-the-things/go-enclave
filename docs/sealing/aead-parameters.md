# Sealing — AEAD and KEK derivation parameters (row enclave-aead-parameters)

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-10
> Conflicts with this document are defects. Fix them here first.

## Scope

The sealing AEAD and KEK derivation recorded in every sealed blob.

## Acceptance

The sealing AEAD and the KEK derivation are recorded identifiers in each sealed blob's header (defaults AES-256-GCM, HKDF-SHA-256), chosen from the allowed set (AES-256-GCM, ChaCha20-Poly1305 outside FIPS; HKDF-SHA-256/384/512), and an unsealed blob names what opened it. Acceptance: a blob sealed with ChaCha20-Poly1305 and HKDF-SHA-384 unseals after restart; a blob without the header unseals as today.
