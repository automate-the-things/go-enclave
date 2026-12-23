# arm-trustzone backend — design

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-12
> Conflicts with this document are defects. The code in [`backends/armtrustzone`](../../backends/armtrustzone) is canonical: fix this document to match it.
> The design of the backend that reaches OP-TEE through the [backend seam](architecture.md). Its API is in [user](user.md#arm-trustzone) and [engineering](engineering.md#arm-trustzone); its integration harness is [backend-conformance](../backend-conformance/engineering.md#the-arm-trustzone-harness).

## Problem

The locked-memory and secretmem backends keep material in the memory of the
process that uses it. On Arm, TrustZone splits the processor into a normal
world, which runs Linux and the program, and a secure world, which runs a
Trusted Execution Environment (TEE) such as OP-TEE. Code and keys in the
secure world are out of reach of the normal-world kernel and of every process.

The `arm-trustzone` backend connects go-enclave to a Trusted Application (TA)
in OP-TEE. It provides two things:

- **Random bytes from the secure world.** `Random(ctx, n)` fills a memory
  enclave handle with bytes the TA's random number generator produced.
- **Key sealing in the secure world.** `KeyProtector()` returns an
  `enclave.KeyProtector` whose sealing key lives in the TA, so a sealer's
  data-encryption keys are wrapped by a key the normal world never holds.

Neither keeps the caller's bytes in the secure world. A handle from `Random`
is normal-world memory from `enclave.NewMemorySized`, readable by the
normal-world process and kernel like any memory enclave. Holding material in
secure-world RAM through trusted-firmware's vault trusted application is
planned ([SPEC](../SPEC.md#features)); the `KeyProtector` is to move to
go-xkms ([removal](../SPEC.md#key-operation-api-removal)).

## Shape

| Piece | What it is |
|---|---|
| `Connect(endpoint) (*Backend, error)` | Opens the TEE device, checks it is a GlobalPlatform TEE, opens a session with the TA by UUID and checks its interface with GET_INFO. |
| `*Backend` | An `enclave.Backend` and `enclave.Prober` named `arm-trustzone`, rank 2. Its native API is `Random`, `KeyProtector` and `Close`. |
| `Connector` | A value to register by name before connecting. Its `Connect` returns the backend as an `enclave.Backend`. It is no `Prober`. |
| handles from `Random` | Memory enclaves (`ByteAccess`) whose `Backend()` is the `*Backend` that filled them. |
| `*KeyProtector` | An `enclave.KeyProtector` and `enclave.HealthReporter` for `ModePerOperation`, over the TA's SEAL and UNSEAL commands. |

The backend implements `Prober`, so [`Detect`](../backend-detection/architecture.md)
can select it. Rank 2 places it above secretmem (1) and locked memory (0):
its random bytes come from the secure world, beyond the reach of this
process's memory. It is not an `Importer`, `Sweeper`, `Attester` or
`Confiner`, so `OpenIn` and `WithBackend` refuse it with a
`*CapabilityError` ([a missing capability](architecture.md#a-missing-capability)).

## The TA interface

The TA is built outside this repository. Its interface, which this client
drives, is fixed by its header `tfw_ta.h` at the release the fixture pins
(`TRUSTED_FIRMWARE_TAG` in [`scripts/tool-pins.sh`](../../scripts/tool-pins.sh)):

| Item | Value | Parameters |
|---|---|---|
| UUID | `23751b49-3a76-4e49-b63c-e5853742fa1f` (RFC 9562, version 4) | – |
| `GET_INFO` | `0x00000001` | param 0 `VALUE_OUTPUT`: `a` the interface version, `b` the flags |
| `GET_RANDOM` | `0x00000002` | param 0 `MEMREF_OUTPUT`: 1 to 4096 bytes |
| `SEAL` | `0x00000003` | param 0 `MEMREF_INPUT`: plaintext; param 1 `MEMREF_INPUT`: associated data, may be empty; param 2 `MEMREF_OUTPUT`: the sealed blob |
| `UNSEAL` | `0x00000004` | param 0 `MEMREF_INPUT`: the sealed blob; param 1 `MEMREF_INPUT`: associated data; param 2 `MEMREF_OUTPUT`: the plaintext |
| Interface version | `1` | – |
| Info flags | `0` | – |
| Random size | `1` to `4096` | – |

SEAL and UNSEAL return `TEE_ERROR_SHORT_BUFFER` (`0xFFFF0010`) with the size
they needed in param 2's size; UNSEAL returns `TEE_ERROR_MAC_INVALID`
(`0xFFFF3071`) for a tampered blob. A TA release without SEAL answers it as
it answers any command it does not define.

The client accepts only interface version 1 with flags 0, at `Connect` and in
`Probe`. Anything else is an `*InterfaceError`, so a newer TA is never driven
by an older client.

trusted-firmware `v0.5.2-alpha` adds a second TA, the vault, with its own header
`tfw_vault_ta.h` ([copy at v0.5.2-alpha](../reference/tfw_vault_ta.h)). The
client does not drive it yet ([Vault storage](#vault-storage)):

| Item | Value | Parameters |
|---|---|---|
| UUID | `5d6a0cd6-896f-4bf2-853c-320dfd1fd741` (RFC 9562, version 4) | – |
| Logins | `GROUP`, `APPLICATION`, `USER_APPLICATION`, `GROUP_APPLICATION`; any other answers `TEE_ERROR_ACCESS_DENIED` | open session takes no parameter |
| `GET_INFO` | `0x00000001` | param 0 `VALUE_OUTPUT`: `a` the interface version, `b` the flags |
| `STORE` | `0x00000002` | param 0 `MEMREF_INPUT`: the bytes; param 1 `MEMREF_OUTPUT`: the handle |
| `FETCH` | `0x00000003` | param 0 `MEMREF_INPUT`: the handle; param 1 `MEMREF_OUTPUT`: the bytes |
| `WIPE` | `0x00000004` | param 0 `MEMREF_INPUT`: the handle |
| `LIST` | `0x00000005` | param 0 `MEMREF_OUTPUT`: the caller's handles |
| `MAINT_STATS` | `0x00000101` | param 0 `VALUE_OUTPUT`: `a` items, `b` bytes, all clients; maintenance identity only |
| `MAINT_WIPE_ALL` | `0x00000102` | param 0 `VALUE_OUTPUT`: `a` items wiped; maintenance identity only |
| Interface version | `1` | – |
| Info flags | `0` | – |
| Item size | `1` to `4096` | – |
| Handle | 16 random bytes | – |

## Data flow

1. `Connect(endpoint)` opens the device (`/dev/tee0`), checks
   `TEE_IOC_VERSION` reports a GlobalPlatform TEE, opens a public-login session
   with the TA by its UUID, and runs GET_INFO. A missing device, a missing TA,
   a refused session or another interface version is a typed error, and
   everything opened so far is closed.
2. `Probe(ctx)` runs GET_INFO again. `Detect` calls it.
3. `Random(ctx, n)` refuses `n < 1` before the TA is called, allocates a
   memory enclave of `n` bytes and fills it through GET_RANDOM in chunks of
   at most 4096 bytes. On any failure, a cancelled `ctx` included, the
   enclave is destroyed and no handle is returned.
4. Calls to the TA are serialized on the session. A caller waiting for the
   session leaves with its context's error as soon as the context ends. A
   cancelled `ctx` during a call issues `TEE_IOC_CANCEL`.
5. With `WithVaultGroup(gid)`, `Connect` first reads `/etc/group` and
   `/etc/passwd` and refuses with `*VaultGroupError` (`ErrVaultGroupRefused`)
   unless the group's only member, by member list and by primary gid, is the
   effective uid's account; a missing group or an unreadable database is a
   refusal too. It then opens a second session, on the vault TA's UUID with
   `GROUP` login as that gid, and checks the vault's GET_INFO pair. Without
   the option no vault session opens, `*Backend` implements no `Import`
   and `Backend.Vault` returns `ErrVaultGroupUnset`; with it,
   `Backend.Vault` and `Connector.Connect` return the `*VaultBackend` that
   imports.
6. `Import(ctx, material, opts...)` checks the options, the context and the
   length before any call, STOREs the item and wipes `material` on every
   return. Each `WithBytes` FETCHes the item into a locked buffer that is
   destroyed when the callback returns; `Destroy` WIPEs it. A full store is
   `ErrVaultFull`, a size outside 1 to 4096 bytes `ErrVaultItemSize` and an
   item the vault does not hold `ErrVaultItemUnknown`.
7. `Sweep(ctx)` releases every live handle, vault items and `Random`
   handles, and never waits: a handle a call in flight holds, or an item
   whose wipe finds the vault session busy, counts as held.
8. `Close` wipes the live vault items, waiting out a read in flight on each
   and waiting for the vault session within the wipe bound, ends the sessions and closes the device. It waits out a
   call in flight and is idempotent; later calls return `ErrBackendClosed`.

## Trust boundary

The bytes cross a buffer shared between the secure world and the normal
world: the `MEMREF` parameter. Whatever the TA holds in the secure world
before it writes that buffer is the TA's to wipe. On the go-enclave side:

- **Registered memory.** Where the driver claims `TEE_GEN_CAP_REG_MEM` and
  accepts the handle's own locked, guarded pages through
  `TEE_IOC_SHM_REGISTER`, the TA writes into them. There is no copy, and
  the handle's own zeroization on `Destroy` wipes the bytes. Each buffer whose
  address is passed to the driver is pinned (`runtime.Pinner`) until the
  driver releases it.
- **Driver shared memory.** Otherwise, when the driver does not claim the
  capability or refuses to register the pages (secretmem pages, for one,
  cannot be pinned), the backend allocates driver shared memory
  (`TEE_IOC_SHM_ALLOC`, `mmap`), copies each chunk into the handle, and
  zeroes the shared buffer after each copy and before `munmap`, on every path,
  an error or a cancelled `ctx` included.

`Random` keeps nothing in the secure world. The bytes leave it as soon as
they are produced, and the handle in the normal world is their only holder.

**The vault boundary is the service account.** The vault TA keys its items
to the client identity the Linux TEE core computes for the session, and the
vault session logs in with `GROUP` on a dedicated group whose only member is
the service account of the process that holds the backend. Every process in
that group, which is every process of that service account, can list and
fetch the group's items: the vault does not tell one process from another
inside the account. The connect-time group check keeps any other account
out of the group; it does not keep another process of the same account out.
It reads the local files `/etc/group` and `/etc/passwd` only: a member that
an NSS source such as LDAP or sssd adds is not seen, so the vault group and
the service account belong in the local files.
Application-bound login (`APPLICATION` and its variants), which binds the
items to one executable, is the intended end state once the Linux TEE core
computes a client identity for it; today the core refuses those logins with
`EINVAL`.

## KeyProtector

`(*Backend).KeyProtector()` returns an `enclave.KeyProtector` and
`enclave.HealthReporter` for `ModePerOperation`: `Protect` runs SEAL on the
key and `Unprotect` runs UNSEAL on the blob. The key the blob is sealed under
lives in the TA; the blob is a generic provider blob, opaque to go-enclave.

- **Associated data.** Both commands carry the fixed ASCII label
  `go-enclave v1 TrustZone KeyProtector`, so a blob the TA sealed for another
  client never opens as a go-enclave key.
- **SEAL's output.** The output buffer starts at `len(key) + 64` bytes. On
  `TEE_ERROR_SHORT_BUFFER` it is retried once, at the size the TA reported,
  and refused above 4096 bytes. Any other failure, or a reported size of zero
  or above the buffer, is a `*CommandError` (`ErrCommandFailed`).
- **UNSEAL's output.** When the driver claims `TEE_GEN_CAP_REG_MEM` and
  registers `key`'s pages, the TA writes into the caller's `key` directly.
  Otherwise, a registration the driver refuses included, the plaintext lands
  in driver shared memory, is copied into `key` when its size is `len(key)`,
  and the shared memory is wiped.
- **Error mapping.** On UNSEAL, `TEE_ERROR_MAC_INVALID`,
  `TEE_ERROR_BAD_FORMAT` (`0xFFFF0005`), `TEE_ERROR_SHORT_BUFFER` and a
  plaintext of a length other than `len(key)` all match
  `enclave.ErrSealedAuthentication`. So do an empty blob, a blob above 4096
  bytes and an empty `key`, which are refused before the TA is called. Any
  other result, `TEE_ERROR_BAD_PARAMETERS` among them, is a `*CommandError`.
  Driver failures are a `*DeviceError`, and a closed backend is
  `ErrBackendClosed`. `key` is zeroed on every failure.

It meets the [provider contract](../sealing/engineering.md#provider-contract):

- UNSEAL authenticates every blob.
- `Unprotect` writes exactly `len(key)` bytes into the caller's `key`.
- `Protect` keeps no key, and its copy in driver shared memory is wiped.
- The blob is copied, never kept or changed.
- An ended context is refused before the TA is called, and one ending during
  the call cancels it.
- Infrastructure failures are the backend's own typed errors.
- Concurrent calls are serialized by the session lock.
- `Health` returns nil without blocking: a failure to reach the TA is
  reported by the call that needs it.

A blob opens only on the device and TA that sealed it.

## Testing

### Testing without the fixture

The client reaches the kernel through a small driver seam: open, ioctl,
shared-memory register, mmap, munmap and close. An ordinary `go test`
replaces it with a fake TEE driver (`faketee_linux_test.go`) whose TA seals
with AES-GCM. The fake runs the provider suite, the parameter wiring of SEAL
and UNSEAL, the short-buffer retry, tampered blobs and cancellation. It runs
each with registered memory and with driver shared memory, and fails if any
shared memory or session outlives the call.

Other unit tests check the ioctl struct layouts, offsets and numbers against
the pinned [`tee.h`](../reference/linux-uapi-tee.h), the `TEEC_UUID` byte
order of [RFC 9562](../reference/rfc9562.txt), the chunk plan, GET_INFO's
acceptance, and `Connect` on a missing device and off Linux.

### Conformance on OP-TEE

The fake proves the client's use of the driver ABI. Conformance runs against
a real OP-TEE secure world. `conformance_optee_test.go` (build tag `optee`)
connects to `GO_ENCLAVE_OPTEE_ENDPOINT` and runs:

- `TestBackendConformance_OnOPTEE`: `backendtest.TestBackend` with the probe
  and a random-filled handle case;
- `TestKeyProtectorConformance_OnOPTEE`: `providertest.TestProvider` against
  the `KeyProtector`.

`make integration-test-arm-trustzone` builds the test as a static
`linux/arm64` binary with `CGO_ENABLED=0`, shares it with the guest of the
pinned OP-TEE fixture (TF-A, OP-TEE OS and Linux on QEMU `virt`), and runs it
there. The fixture image is pinned by digest (`OPTEE_FIXTURE_IMAGE` in
[`scripts/tool-pins.sh`](../../scripts/tool-pins.sh)), so CI uses its prebuilt
stack and never builds it. A missing endpoint fails the run; it never skips.

### SEAL on the pinned TA

GET_INFO cannot tell whether a TA has SEAL: a TA reports interface version 1
and flags 0 with SEAL and without it, and no error code proves SEAL absent,
since a TA with SEAL can answer `TEE_ERROR_BAD_PARAMETERS` to a malformed SEAL
call and to an unknown command alike. The fixture therefore declares it in
`GO_ENCLAVE_OPTEE_SEAL`:

| Value the test sees | Behavior of `TestKeyProtectorConformance_OnOPTEE` on a SEAL error |
|---|---|
| empty or `required` | Fails. |
| `absent:<release>` | Skips on `TEE_ERROR_BAD_PARAMETERS` or `TEE_ERROR_NOT_SUPPORTED` from SEAL, only when `<release>` is `v0.4.2-alpha` (`opteeSealAbsentRelease`), the pinned release, which does not have SEAL and UNSEAL. Fails otherwise. `v0.5.2-alpha`'s [`tfw_ta.h`](../reference/tfw_ta.h) defines `TFW_TA_CMD_SEAL` (`0x3`, line 29) and `TFW_TA_CMD_UNSEAL` (`0x4`, line 31); a fixture run at `v0.5.2-alpha`, once its image exists, is the evidence that its TA answers them. Once the pins move to it its declaration `absent:v0.5.2-alpha` never skips and a missing SEAL fails the run. A pin without SEAL must raise both. |
| anything else | Fails. |

`make integration-test-arm-trustzone` with `GO_ENCLAVE_OPTEE_SEAL` empty, the
default, makes the fixture pass `absent:<TRUSTED_FIRMWARE_TAG>`; set it to
`required` to turn the skip into a failure. A SEAL that works runs the suite
under every value. `TestSealDecision` runs this decision against the fake
TEE.

## Benchmark

The backend is for short-lived open/use/close of material, not hot bulk
buffers, so the benchmark measures that pattern. The harness is in
`bench_test.go`: each benchmark has two sub-benchmarks, `Random`, the body
the earlier figures were measured with, and `Vault`, and each reports
operations per second (`ops/s`) and time per operation (`ns/access`):

| Benchmark | One iteration |
|---|---|
| `BenchmarkOpenUseClose/Random` | `Connect` (open session on the pinned TA, then `GET_INFO`), one `Random` of 32 bytes into locked memory, `Destroy` of the handle, `Close` (close session, close the device) |
| `BenchmarkOpenUseClose/Vault` | `Connect` with a vault group (the pinned TA's session and `GET_INFO`, then the vault TA's session under its GROUP login and `GET_INFO`), `Import` of 32 bytes with `WithPurpose(PurposeMaterial)`, one read of the stored item into a locked buffer, `Destroy` of the item, `Close` |
| `BenchmarkAccess/Random` | One `GET_RANDOM` of 32 bytes into a locked buffer, on one session opened before the loop |
| `BenchmarkAccess/Vault` | One read of a 32-byte item into a locked buffer, the item stored before the loop on one vault session |

The session calls are those of the GlobalPlatform TEE Client API as the
client already drives them (open session, invoke, close), over the TEE
subsystem's ioctls ([copy](../reference/linux-uapi-tee.h)), with the TA
named by its `TEEC_UUID` ([RFC 9562](../reference/rfc9562.txt)). The
`Vault` bodies need a backend connected with `WithVaultGroup`; on a backend
without one they fail at `Vault`.

Where it runs:

- `TestBenchHarness_Fake`, in the untagged unit build, runs every body, the
  `Random` and the `Vault` bodies, once through `testing.Benchmark` against
  the fake TEE with the fake vault TA and a vault group configured, with and
  without registered memory. It also runs both benchmarks with the `Random`
  bodies alone on a backend connected without a vault group, as the fixture
  runs them. It checks the harness (iterations run, both metrics reported,
  no device fd, session or shared-memory object left); its timings are not
  results.
- `BenchmarkOpenUseClose` and `BenchmarkAccess` in `conformance_optee_test.go`
  (build tag `optee`) run on `GO_ENCLAVE_OPTEE_ENDPOINT`; a missing endpoint
  fails them. They run the `Random` bodies only: they `Connect` with no
  vault group, and the pinned fixture image holds no vault TA, so the
  `Vault` bodies would fail there at `Vault`.
  `make integration-test-arm-trustzone` runs them in the guest after the
  conformance tests, with `-test.benchtime=2s`, and a benchmark failure
  fails the target. The output records the figures.
- The `Vault` bodies join the fixture run when the fixture image holds the
  vault TA: the `optee`-tagged benchmarks then connect with
  `WithVaultGroup` and run every body, and a failed body fails them as it
  does on the fake. Until then the `Vault` bodies run only on the fake TEE.

Fixture figures come from that `optee`-tagged run, for the `Random` bodies
today. The fixture is OP-TEE on QEMU `virt`, emulated: its
figures are fixture figures and say nothing about any hardware. Hardware
figures are a later slice of the row: the same `optee`-tagged benchmarks on
an i.MX 95. The SPEC's targets (thousands of
open/use/close operations per second, microseconds per access) are for an
i.MX 95, and no figure from one is recorded: the harness has run only on
the fake TEE and the fixture. The FRDM-IMX95 board is the i.MX 95 named for
those figures ([Decisions](#decisions)).

## Vault storage

The SPEC plans material held in secure-world RAM by trusted-firmware's vault
trusted application, reached over OP-TEE. trusted-firmware publishes the
vault TA's interface at `v0.5.2-alpha` in
`tfw_vault_ta.h` ([copy](../reference/tfw_vault_ta.h)), and go-enclave
implements it as written: the client's vault commands and the backend's
vault handle (`Import`, `Sweep`, `Close`) build to it. The interface settles
what was open:

| Item | Published value |
|---|---|
| UUID | A TA of its own, `5d6a0cd6-896f-4bf2-853c-320dfd1fd741`, beside the TA above |
| Logins | A session opens only with `GROUP`, `APPLICATION`, `USER_APPLICATION` or `GROUP_APPLICATION` (`tfw_vault_ta.h` lines 17 to 19 and 56 to 59); `PUBLIC` and `USER` answer `TEE_ERROR_ACCESS_DENIED`. The Linux TEE user API defines all six as the login classes a client passes in `clnt_login` ([`linux-uapi-tee.h`](../reference/linux-uapi-tee.h) lines 187 to 192 and 248) and withholds from user space only the range `0x80000000` to `0xBFFFFFFF` (lines 194 to 196): the header does not refuse the application logins. Which logins the driver accepts, and how it fills the identity OP-TEE reports, is driver code no copied text shows. So the vault's trust boundary is that identity (`tfw_vault_ta.h` lines 20 and 21): every client OP-TEE reports with the same login and UUID opens the vault as the same identity and reaches the same items |
| Commands | `GET_INFO`, `STORE`, `FETCH`, `WIPE`, `LIST`; `MAINT_STATS` and `MAINT_WIPE_ALL` for the one maintenance identity fixed at the TA's build |
| Parameters | `STORE` takes the bytes and answers a handle; `FETCH` takes the handle and fills a buffer the client allocates (a short one answers `TEE_ERROR_SHORT_BUFFER` with the size); `WIPE` takes the handle. The TA names an item: a handle is 16 random bytes from the TA, never a counter, and the caller gives none |
| Limits | An item is 1 to 4096 bytes (outside: `TEE_ERROR_BAD_PARAMETERS`); how many fit is the TA's heap, set at its build, not a count; a store that does not fit answers `TEE_ERROR_OUT_OF_MEMORY` and keeps nothing |
| Version and flags | `GET_INFO` answers interface version 1 and flags 0, the same pair as the TA above: the UUID, not the pair, tells the two apart |
| Error codes | `TEE_ERROR_ITEM_NOT_FOUND` for a handle never handed out, wiped or another client's; `TEE_ERROR_OUT_OF_MEMORY` for a full store; `TEE_ERROR_SHORT_BUFFER`; `TEE_ERROR_BAD_PARAMETERS`; `TEE_ERROR_ACCESS_DENIED`; `TEE_ERROR_GENERIC` when the TA's random source fails |
| Binding | An item is bound to the login and UUID of the client that stored it; `FETCH`, `WIPE` and `LIST` act on the caller's own items only |
| Lifetime | An item lives until `WIPE`, `MAINT_WIPE_ALL`, a reboot or the end of the TA instance. The TA is one instance kept alive across sessions, so an item outlives the session that stored it and a client crash; any session of the same client identity may use its handle |

### Decisions

These are settled for the vault:

1. **The interface comes first, from trusted-firmware.** trusted-firmware
   published the vault TA interface at `v0.5.2-alpha`. Every go-enclave
   slice of the vault (the client commands, the backend handle, conformance
   and benchmarks) builds to that header as written.
2. **RAM only.** Items are held in secure-world RAM and never in flash: no
   RPMB and no REE file system. An item does not outlive the secure world
   that holds it.
3. **Use is a read.** Using an item reads it out: `ByteAccess.WithBytes`
   copies the item into a locked normal-world buffer for the callback, and
   wipes the buffer when the callback returns. No operation on the item runs
   in the secure world on the caller's behalf.
4. **The vault is its own TA.** The vault answers on its own UUID and
   announces interface version 1 with flags 0, the pair the TA above
   announces, so `GET_INFO` cannot tell the two apart; only the UUID does.
   The vault has no random command: `Random` stays on the TA above, and its
   bytes are held in locked normal-world pages, not in the secure world.
   The backend holds two sessions: one on the TA above, for `Random` and the
   `KeyProtector`, and one on the vault, for items. Neither needs a
   trusted-firmware change. The session on the TA above keeps `PUBLIC`.
   The vault refuses `PUBLIC` and `USER` with `TEE_ERROR_ACCESS_DENIED`,
   and the Linux TEE core computes a client identity only for `PUBLIC`,
   `USER` and `GROUP`, refusing the three application logins with `EINVAL`
   before the driver opens a session. `GROUP` is the one login both accept,
   so the client opens the vault with `GROUP` login.
   **Settled (owner ruling 1961):** the vault session opens with `GROUP`
   login on a dedicated group whose only member is the service account of
   the process that holds the backend. The gid is configuration the caller
   passes (`WithVaultGroup`), never the effective gid by default; without
   it no vault session opens and every vault operation returns a typed
   sentinel error (`ErrVaultGroupUnset`). At start the backend reads
   `/etc/group` and `/etc/passwd` and refuses, fail closed, with a typed
   error naming the group and the extra member (`*VaultGroupError`,
   `ErrVaultGroupRefused`) when any account other than the effective uid's
   is in the group, by the member list or by primary gid. A missing group
   or an unreadable database is a refusal too. The vault boundary is that
   service account: every process in the group can list and fetch its
   items ([Trust boundary](#trust-boundary)). APPLICATION logins are the
   intended end state; the Linux TEE core refuses them today with `EINVAL`.
5. **The fixture image is built from the trusted-firmware release.**
   trusted-firmware publishes no prebuilt image at `v0.5.2-alpha`: this
   repository's `ghcr-optee-fixture` workflow, dispatched by a person, builds
   the image from the release with `scripts/optee-fixture.sh` and
   go-enclave pins it by digest ([the fixture](#the-fixture-runs-in-its-own-image)).
   The fixture stays on `v0.4.2-alpha` until that image exists:
   `TRUSTED_FIRMWARE_TAG`, `TRUSTED_FIRMWARE_COMMIT` and `OPTEE_FIXTURE_IMAGE`
   then move to `v0.5.2-alpha` together, in the commit that carries the new
   image's digest, and the workflow's `TAG` and `CONFIG_DIGEST` move with them.
6. **The i.MX 95 board is the FRDM-IMX95 development board on the owner's
   workstation's USB.** The hardware figures ([Benchmark](#benchmark)) are
   measured on it from that workstation, with the vault TA and OP-TEE that
   trusted-firmware builds for the i.MX 95. Nothing permanent is written to
   the board: no fuse, SRK hash, AHAB closure or enclave lifecycle change.

## Design choices

### A nested module

The backend is the nested module `backends/armtrustzone`, with its own
`go.mod`, released under prefixed tags (`backends/armtrustzone/vX.Y.Z`). It
requires the root module, never the reverse, with no `replace` or `go.work`.

- **Why not the root module.** The root module holds no hardware-specific
  code and keeps `golang.org/x/sys` as its only dependency.
- **Why not a separate repository.** The backend, the seam it implements and
  the `backendtest` harness change together in one pull request and one CI
  run. A separate repository would need a second CI and a cross-repository
  version bump for every seam change.
- **Cost.** A release that changes the backend cuts a second, prefixed tag. A
  root API change must be tagged before the nested module can require it. The
  build gates cover each module listed in `BACKEND_MODULES`.

### Pure Go over the TEE ioctls

The client speaks the Linux TEE subsystem's ioctl interface
(`include/uapi/linux/tee.h`) through `golang.org/x/sys/unix`, with the
GlobalPlatform TEE Client API's semantics (`TEEC_InitializeContext`,
`TEEC_OpenSession`, `TEEC_InvokeCommand`, the `TEEC_Operation` parameter
types, `TEEC_UUID`). It does not use cgo over OP-TEE's `libteec`.

- **Why.** The test binary stays static and runs in the guest as built. The
  build needs no cross C toolchain or arm64 sysroot. The module adds no
  dependency beyond `golang.org/x/sys`. Registered shared memory (the
  [trust boundary](#trust-boundary)) is reachable directly.
- **Cost.** The module carries its own client of the ioctl ABI. Its struct
  layouts and ioctl numbers are checked against the pinned kernel header, and
  a kernel bump re-checks them. `libteec`'s behavior (session login, parameter
  encoding, the RFC 9562 byte order of `TEEC_UUID`) is reimplemented rather
  than inherited.

### The fixture runs in its own image

The `optee` CI job runs in a prebuilt OP-TEE QEMU fixture image, not in
go-enclave's toolchain image. trusted-firmware builds and publishes that
image in its release, and go-enclave pins it by digest. The fixture's host
packages belong to the fixture; copying them into the toolchain image would
grow every other job's image and drift from the pin. A local run without `OPTEE_FIXTURE_IMAGE` builds
the stack on the host instead, which fetches and builds several GB on its
first run.

## What it does not do

- A `RootUnsealer`: the `KeyProtector` serves `ModePerOperation` only, and no
  key is kept in the secure world for go-enclave beyond the TA's sealing key.
- `Attester` or `Confiner`.
- Run on any platform but Linux: elsewhere `Connect` returns a
  `*PlatformError` before any I/O.
- Run conformance on a hardware board in CI. CI runs OP-TEE on QEMU `virt`.
- Hold `Random`'s bytes in the secure world: the vault has no random
  command, so they stay in locked normal-world pages.
- Bind vault items to one executable or one process: under `GROUP` login
  every process of the service account reaches them, until the Linux TEE
  core accepts the application logins ([Trust boundary](#trust-boundary)).
- Reach vault items from `enclave.WipeAll`: `Sweep` or `Close` wipes them.

## References

- GlobalPlatform, *TEE Client API Specification* v1.0 (GPD_SPE_007):
  <https://globalplatform.org/specs-library/tee-client-api-specification/>.
  Its licence forbids a copy; it is referenced by title and URL only.
- RFC 9562, *Universally Unique IDentifiers (UUIDs)*: the TA's UUID (version
  4) and its byte layout in `TEEC_UUID`
  ([copy](../reference/rfc9562.txt)).
- Linux, `include/uapi/linux/tee.h`: the TEE subsystem's ioctl interface, at
  the kernel the fixture pins ([copy](../reference/linux-uapi-tee.h)).
