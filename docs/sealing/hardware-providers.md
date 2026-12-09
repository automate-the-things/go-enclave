# Hardware KeyProtector providers — design

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-09
> Conflicts with this document are defects. go-enclave ships no hardware `KeyProtector` provider: the TPM and TrustZone providers it once carried moved to go-xkms, and the secure-element provider below is an outline for go-xkms with its open questions.
> Where the hardware providers behind the [`KeyProtector` seam](engineering.md#provider-contract) live, and the outline of the secure-element provider.

This page belongs to the `keyprotector-providers` row ([SPEC](../SPEC.md)).
go-enclave owns the protected-memory primitives, the sealing envelope and the
`KeyProtector` seam, and ships one provider behind it: memory
(`SoftwareProvider`). Hardware providers, a TPM, a TrustZone trusted
application or a secure element, belong to
[go-xkms](https://github.com/jeremyhahn/go-xkms) ([SPEC scope](../SPEC.md#scope)).
go-enclave protects key material at rest; it does not sign, decrypt or
perform other key operations with a device, which belong to a crypto library
above it.

## Problem

A `ModePerOperation` sealer hands every data key (DEK) to its provider's
`Protect` and stores the blob it gets back
([Sealed envelope](engineering.md#sealed-envelope)). The memory provider
(`SoftwareProvider`) keeps its protect key in this process's locked memory,
so a sealed value is no safer at rest than the process that sealed it. A TPM
or a secure element holds a key the process can use but never read; a provider over one
makes a sealed value openable only on the device that sealed it.

The [provider contract](engineering.md#provider-contract) is fixed, and a
hardware provider meets it unchanged. Its blob is a
[generic provider blob](engineering.md#generic-providers): opaque to
go-enclave (contract item 4), so its layout is the provider's own and
contract v1 gains no byte.

## Where the providers went

The TPM 2.0 provider (once the nested module `backends/tpm`) and the
TrustZone provider (once `(*armtrustzone.Backend).KeyProtector`, over the
OP-TEE trusted application's SEAL and UNSEAL commands) are removed from
go-enclave. A caller takes them from go-xkms and passes them to
`enclave.WithKeyProtector` as before: the seam, its
[contract](engineering.md#provider-contract) and `SoftwareProvider` are
unchanged, and go-xkms runs the [provider conformance](../provider-conformance/user.md)
suite against each. The `backends/armtrustzone` module keeps the
arm-trustzone memory backend; only its `KeyProtector` left.

## Secure-element provider (outline)

A PKCS#11 provider, proposed for go-xkms, not go-enclave: go-enclave gains no
module, dependency or code for it. Nothing here is decided beyond the shape;
the [open questions](#open-questions) must be answered before go-xkms builds
it.

- **Key:** one AES-256 secret key in the token, `CKA_TOKEN`, `CKA_SENSITIVE`,
  `CKA_ENCRYPT` and `CKA_DECRYPT` true, `CKA_EXTRACTABLE` false, found by its
  `CKA_ID`. The provider uses the key; it never reads it.
- **Protect:** `C_EncryptInit` with `CKM_AES_GCM` (a 96-bit nonce, a 128-bit
  tag, the label `go-enclave v1 PKCS#11 KeyProtector` as AAD), then
  `C_Encrypt` of the key.
- **Unprotect:** `C_DecryptInit` and `C_Decrypt` into a locked transient,
  copied into `key` only when the tag verified and the length is `len(key)`.
  A tag failure (`CKR_ENCRYPTED_DATA_INVALID`), a `CKA_ID` the token does not
  hold, a wrong version byte and a malformed blob match
  `ErrSealedAuthentication`; every other `CKR_` code is the provider's own
  error.
- **Health:** nil unconditionally.

| Offset | Length | Field |
| --- | --- | --- |
| 0 | 1 | version = 1 |
| 1 | 1 | k: length of the key's `CKA_ID` |
| 2 | k | the key's `CKA_ID` |
| 2 + k | 12 | GCM nonce |
| 14 + k | n + 16 | ciphertext of the n-byte key, then the GCM tag |

## Open questions

The numbering continues the earlier design's, whose questions 1 to 7 were
the TPM provider's and left with it.

8. **Secure element: cgo.** A PKCS#11 binding loads a C library: the common
   Go bindings need cgo. Options: a cgo binding confined to the provider's
   module; a pure-Go loader; or a separate helper process. Open.

   Proposed answer (for owner sign-off): a pure-Go loader in go-xkms, in
   the provider's own package, so the provider builds with `CGO_ENABLED=0`
   and go-enclave gains nothing; a helper process is rejected because the
   key would cross an IPC boundary the provider does not control, and a cgo
   binding would bring a C toolchain into the static and cross builds.
   Whether a third-party pure-Go loader dependency is preferable to cgo
   confined to that package is the owner's taste.
9. **Secure element: test fixture.** SoftHSM in a CI fixture job, as a
   software TPM was for the TPM provider, is the obvious choice; whether its
   GCM behaviour matches the tokens the provider targets is not established.
   Open.

   Proposed answer (for owner sign-off): SoftHSM v2, at its latest release,
   in a CI fixture job that runs `providertest` (the residue sweep
   included, with no skip); it is a real PKCS#11 token driven through the
   same library interface, not a mock in the provider's code. The suite
   asserts only the contract and the blob layout, not token-specific GCM
   behaviour, so a difference on another token shows as a failing run on
   that token; which hardware token, if any, gets a recurring run is the
   owner's choice.
10. **Secure element: nonce and limits.** A random 96-bit nonce bounds a key
    at 2^32 encryptions (NIST SP 800-38D), a count no single process can
    enforce across processes; and some tokens in FIPS mode refuse a
    caller-supplied GCM nonce and generate their own. Whether the provider
    asks the token for the nonce, and how the limit is enforced, is open.

    Proposed answer (for owner sign-off): the provider supplies a random
    96-bit nonce from `crypto/rand` and does not enforce the limit; the
    limit is documented as the operator's, met by provisioning a new key
    under a new `CKA_ID` well before 2^32 seals, and old blobs still open
    because each names its key. This keeps the provider stateless across
    processes; the blob already stores the nonce, so token-generated nonces
    can be added later without a layout change. Whether FIPS-mode tokens
    that refuse a caller nonce are a target for the first code slice is the
    owner's call.
11. **Secure element: key provisioning and login.** Who creates the token key
    (the provider on first use, or an operator beforehand), and where the
    user PIN comes from without a credential in configuration.

    Proposed answer (for owner sign-off): an operator provisions the key
    beforehand, and the provider never creates one; at construction it
    checks the key's attributes against the outline and refuses a key that
    is extractable or not sensitive. The caller hands the user PIN to the
    constructor in a locked buffer the provider wipes after `C_Login`, and
    a token with a protected authentication path logs in with no PIN, so
    no credential enters the provider's configuration. Whether the PIN
    arrives as a locked buffer or through a caller callback is the owner's
    taste.
