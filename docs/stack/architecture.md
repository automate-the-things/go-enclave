# Stack — Architecture

> **Status: REFERENCE** · Last verified: 2026-12-09
> Where go-enclave sits in the stack and how each project consumes it. The whole stack is drawn in go-trusted-platform's [Stack Architecture](https://github.com/automate-the-things/go-trusted-platform/blob/main/docs/unified-architecture.md).

go-enclave is the lowest layer (Layer 0): it has no in-house dependency, and every project above that holds a key, a share or a secret holds it in a go-enclave `ByteAccess`. It is a library only. It has no binary, no daemon and no network surface, so it is always embedded in its consumer's process.

```mermaid
flowchart TB
    tp["go-trusted-platform (Layer 5)"]
    qb["go-quicbaas (Layer 4)<br/>TOTP secrets"]
    xk["go-xkms (Layer 3)<br/>key providers, PKCS#11 module, sealed storage"]
    qr["go-qrdb (Layer 2)<br/>secure buffers, cluster keys, key delivery"]
    raft["go-quicraft (Layer 1)<br/>root keys, DEKs, Shamir shares"]
    luks["go-luks2 (Layer 0)<br/>volume keys and passphrases"]
    enc["go-enclave (Layer 0)<br/>ByteAccess · Allocator · Sealed · Backend registry"]
    be["backends/: tpm · armtrustzone · amdsev · inteltdx<br/>(separate modules)"]
    os["Linux: mlock, guard pages, memfd_secret"]

    tp -->|"through go-quicbaas"| qb
    qb --> enc
    xk --> enc
    qr --> enc
    raft --> enc
    luks --> enc
    xk --> luks
    qb --> xk
    qb --> qr
    xk --> qr
    qr --> raft
    be -->|"register through the Backend seam"| enc
    enc --> os
```

| Consumer | How | Mode |
|---|---|---|
| go-quicraft, go-qrdb, go-luks2, go-xkms, go-quicbaas | Import the root package in-process | Embedded |
| go-trusted-platform | Indirectly, through the go-quicbaas SDK | Embedded |
| Any | Remote | None: memory protection only holds inside one process |

The TPM and TrustZone key providers in `backends/` are moving to go-xkms (in progress); the SEV-SNP confiner is in progress and the TDX confiner is future ([SPEC](../SPEC.md)).
