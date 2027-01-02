# Backend conformance — engineering contract

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

The suite holds a backend to the contract in
[backends/engineering.md](../backends/engineering.md). Its design is in
[architecture.md](architecture.md).

## Exported surface

| Identifier | Contract |
|---|---|
| `TestBackend(ctx, cfg) error` | Runs every check once against fresh backends. A nil `ctx` is `context.Background()`. Returns nil, or one of the errors below; a backend's panic is a finding. |
| `Config` | The run's input ([fields](#config)). |
| `HandleCase` | One kind of handle the backend makes ([fields](#handlecase)). |
| `ErrInvalidConfig`, `ConfigError{Field, Reason}` | The `Config` cannot be run; no backend was tested. Returned on its own, not inside a `FindingsError`. Text: `backendtest: Config.<Field> <Reason>`. |
| `ErrUncheckedCapability`, `UncheckedCapabilityError{Case, Capability, Reason}` | A declared capability the suite cannot exercise. Returned on its own when the `Config` shows it up front, and inside a `FindingsError` when a check finds it. `Case` is empty for the backend's own capabilities. |
| `ErrNotMeasured`, `NotMeasuredError{Property, Reason}` | A property could not be measured on this host and the `Config` did not accept that. |
| `ErrAborted`, `AbortedError{Cause}` | `ctx` ended before the run finished. Matches `ErrAborted`, unwraps to `Cause` (`context.Canceled`, `context.DeadlineExceeded`). |
| `FindingsError{Findings []error}` | Every finding of the run, in the order found, never empty. `Unwrap() []error` returns them, so `errors.Is` and `errors.As` reach each one. `Error()` prints one finding per line. |
| `ErrNoEndpoint`, `EndpointError{Variable}` | Never returned by `TestBackend`. A harness reports it when the environment variable that names the endpoint it reaches the backend's device through is empty, so no backend was tested ([arm-trustzone harness](#the-arm-trustzone-harness)). Text: `backendtest: no endpoint is set for the backend: $<Variable> is empty`. |
| `ErrNoRegistration`, `RegistrationError{Backend}` | Never returned by `TestBackend`. A harness reports it when no file built into the test binary registers the backend it tests in-process, so no backend was tested ([arm-trustzone harness](#the-arm-trustzone-harness)). Text: `backendtest: no in-process registration of the backend is built in: <Backend>`. |
| `CheckRefusal(ctx, cfg RefusalConfig) error` | For a hardware backend module, run on a host without its hardware. Checks that `New` and `Probe` refuse with the module's typed unavailable error naming the failing step, register no backend, and leave the process's locked-memory budget unchanged ([fields](#refusalconfig), [checks](#what-checkrefusal-checks)). A nil `ctx` is `context.Background()`. Returns a bare `*ConfigError` (`ErrInvalidConfig`) when `New` or `Step` is nil, nil when the module refuses cleanly, and otherwise a `*FindingsError`. It reads the process-wide registry and budget, so it must not run in parallel with a test that registers a backend or changes the budget. |
| `RefusalConfig` | The module `CheckRefusal` checks ([fields](#refusalconfig)). |
| `PropertyRefusalNew`, `PropertyRefusalProbe`, `PropertyRefusalTyped`, `PropertyRefusalStep`, `PropertyRefusalRegistration`, `PropertyRefusalBudget` | The `Property` of each `*PropertyError` `CheckRefusal` reports: `"refusal-new"`, `"refusal-probe"`, `"refusal-typed"`, `"refusal-step"`, `"refusal-registration"`, `"refusal-budget"`. |
| `ErrBudgetNotMeasured`, `BudgetNotMeasuredError{When}` | Never returned by `TestBackend`. `CheckRefusal` reports it, inside a `FindingsError`, when the installed process allocator's budget cannot be read, so the budget property was not verified and the check fails closed. `When` names the snapshot: `before New`, `after New` or `after Probe`. Text: `backendtest: locked-memory budget not measured <When>`. |
| `PropertyError{Property, Detail}` | One property of the seam the backend did not honor. Several may share a `Property`. Text: `backendtest: <Property>: <Detail>`. |

### `Config`

| Field | Contract |
|---|---|
| `New func() (enclave.Backend, error)` | Required. Returns a fresh backend; a check calls it one or more times, often for each `HandleCase` it covers, so it must tolerate repeated calls. The suite does not close or release a backend. A nil backend, typed nil included, is a finding. |
| `BackendCapabilities []enclave.Capability` | Exactly what the backend itself claims: `CapabilityImport`, `CapabilitySweep`, `CapabilityConfine`, `CapabilityAttest`, `CapabilityProbe`. |
| `Handles []HandleCase` | Required, at least one. |
| `SkipResidueSweep string` | If set, the residue sweep does not run and the reason goes to `Logf`; it is not a `*NotMeasuredError`. |
| `VerifyEvidence func(nonce []byte, evidence enclave.Evidence) error` | Returns nil when the evidence binds `nonce`, an error when it does not, as the attestation's relying party would judge it. Without it every `Attester` the suite meets is an `*UncheckedCapabilityError`: attestation binding is certified only with it. |
| `Logf func(format string, args ...any)` | Receives notes: about skipped optional measurements, one for each residue sweep that ran, one when the `Sweeper` held-borrow probe is skipped, and one when a release of the residue check's own enclave is refused. May be nil. |

### `HandleCase`

| Field | Contract |
|---|---|
| `Name string` | Required, unique among the cases; names the case in every failure. |
| `New func(ctx, b enclave.Backend) (enclave.Handle, error)` | Returns a live handle of `b`, such as a key the device generates. The suite ends the handle, with `Destroy` or the backend's `Sweep`; a check cut short by a panic, a timeout or an ended context can leave it live. A handle returned with an error is dropped, not destroyed. Exactly one of `New` and `Import` is set. |
| `Import []enclave.ImportOption` | For an `Importer`: the option set the suite imports `ImportSize` random bytes with. The case then also checks the purpose's handle contract. |
| `ImportSize int` | Positive for an imported case. |
| `Capabilities []enclave.Capability` | Exactly what this case's handles claim: `CapabilityBytes`, `CapabilityFreeze`, `CapabilitySign`, `CapabilityDecrypt`, `CapabilityAEAD`, `CapabilityDerive`, `CapabilityAttest`. |

### `RefusalConfig`

| Field | Contract |
|---|---|
| `New func() (enclave.Backend, error)` | Required. The module's constructor, such as a `Connect` over the default endpoint. On a host without the hardware it must return a nil interface and the module's typed unavailable error. |
| `Probe func(ctx context.Context) error` | Optional. The module's probe for its hardware that needs no backend from `New`; it must refuse as `New` does. A module whose only probe is the backend's own `Prober.Probe`, run inside `New`, leaves it nil. |
| `Step func(err error) (step string, ok bool)` | Required. Reports whether `err` is the module's typed unavailable error and, if so, the step it names as failing, such as `"open"`: the module's own `errors.As` over its error types. |

## Invariants

1. **Fails closed.** A check that cannot run is a `*NotMeasuredError` or an
   `*UncheckedCapabilityError`, never a pass, with two exceptions that each
   leave a note on `Logf`: `SkipResidueSweep`, the waiver a caller sets, and
   the `Sweeper` held-borrow probe, which does not run when no case claims
   `CapabilityBytes`. A third exception leaves no note: the residue sweep
   covers only cases that claim `CapabilityBytes`, so residue of an opaque
   handle's material is neither measured nor reported.
2. **Typed errors only.** Every error is declared in
   [backendtest/errors.go](../../backendtest/errors.go). A `Config` it refuses
   before any check is a bare `*ConfigError` or `*UncheckedCapabilityError`;
   otherwise the result is nil or a `*FindingsError`.
3. **Only what failed while `ctx` was live is reported.** After it ends a
   compliant backend fails its calls with the context's error, so a later
   failure is the abort, not a finding. A panic is reported either way. No
   further check starts once `ctx` ends.
4. **A fresh backend per check.** Every check that needs a backend calls
   `Config.New` afresh.
5. **No import of `testing`, no new dependency**, and nothing in the root
   package depends on `backendtest`.
6. **The residue check wipes what it holds**: its locked import source, its
   locked needle and the buffer its sweep scans. Other checks leave heap copies
   of a handle's material unwiped, so a `HandleCase` must never make a handle
   that holds a real key.

## Error semantics

| Error | From | Matches |
|---|---|---|
| `*ConfigError` | `TestBackend`, before any check | `ErrInvalidConfig`; `Field` is the field at fault (`New`, `Handles`, `Handles[i]` for a case setting both or neither of `New` and `Import`, `Handles[i].Name`, `Handles[i].ImportSize`, `Handles[i].Capabilities`, `BackendCapabilities`); from `CheckRefusal`, `New` or `Step`. |
| `*UncheckedCapabilityError` | `TestBackend`, before any check or from a check | `ErrUncheckedCapability`. |
| `*FindingsError` | `TestBackend`, `CheckRefusal` | Itself; unwraps to each finding. |
| `*PropertyError` | A check | Itself, by `errors.As`; `Property` is the bold name in [What it checks](#what-it-checks). |
| `*NotMeasuredError` | The residue check | `ErrNotMeasured`. |
| `*AbortedError` | `TestBackend`, last; `CheckRefusal`, inside its `*FindingsError` | `ErrAborted` and the context's error. |
| `*BudgetNotMeasuredError` | `CheckRefusal`, inside its `*FindingsError` | `ErrBudgetNotMeasured`. |
| `*EndpointError` | A harness, before any check | `ErrNoEndpoint`. |
| `*RegistrationError` | A harness, before any check | `ErrNoRegistration`. |

Match with `errors.Is` and `errors.As`, never the text.

## What it checks

Each bold name is the `Property` of the `*PropertyError` the check reports;
the `Property` of backend identity, backend capabilities are exact, handle
capabilities are exact, handle lifecycle, concurrent use and residue is in
lower case. A check that panics is reported as **panic safety**, including a
panic in any goroutine a check starts. A panic in a goroutine the backend
starts itself cannot be recovered and ends the test process.

1. **Configuration**, before any check. `New` is set; `Handles` is not
   empty; case names are non-empty and unique; each case sets exactly one of
   `New` and `Import`, and an imported case a positive `ImportSize`; no
   capability list repeats a capability or holds one from the other side of
   the seam. Each of these is a `*ConfigError`. A capability the enclave
   package does not name, `CapabilityFreeze` without `CapabilityBytes`, and
   `CapabilityImport` with no imported case (no valid import would ever be
   seen to succeed) are refused as unchecked.
2. **Backend identity.** `Config.New` returns a non-nil backend without error,
   and `Name` is a valid backend name and stable.
3. **Backend capabilities are exact** and **handle capabilities are exact**:
   each capability the backend or a case claims is found by type assertion on
   the backend or on that case's handle, and each unclaimed one is not.
4. **Handle lifecycle**, for every case. Making the handle succeeds (an
   imported case needs a backend that is an `Importer`) and returns a non-nil
   handle whose dynamic type is a pointer. `Backend()` is non-nil and is the
   backend under test, before and after `Destroy`: the same value, or one that
   `enclave.As` finds it in; a backend whose type is not comparable is matched
   by `Name`. A new handle is
   alive with a positive `Size`, and an imported one is the material's size.
   After `Destroy` twice, `IsAlive` is false and `Size` is 0. The handle
   must be dead after `Destroy` returned nil or any error but one: a `Destroy`
   that returns
   `ErrLockedMemoryUnavailable`, which the seam documents as resumed by a
   retry, is called again, up to four calls in all. The check fails a nil
   return that leaves the handle alive, `ErrLockedMemoryUnavailable` on all
   four attempts, and any error that leaves the handle alive; another error
   with the handle dead passes it. The `Destroy` of a derived handle, and the
   one that ends a handle in the residue sweep, fail on any error. Every
   error-returning method the handle has then returns `ErrEnclaveDestroyed`:
   `WithBytes` (without calling fn), `EqualTo`, `Freeze`, `Derive` (with no
   handle), `Sign`, `Decrypt`, `Seal`, `Open` and `Attest`. `NonceSize`,
   `Overhead` and `Public()` are unchanged. No nil receiver is manufactured.
5. **Per capability**, on a fresh live handle of every case that claims it,
   or on the backend for a backend capability:
   - **ByteAccess**: the view is `Size` bytes and holds the imported
     material; `WithBytes` returns fn's error; `EqualTo` is true for the
     material and false for an altered byte or a wrong length.
   - **Freezer**: `Freeze` succeeds and is idempotent, the handle stays alive
     with its material, and a write to the `WithBytes` view faults on every
     page and on its first and last byte, each probed on its own. A refused
     `Freeze` leaves the handle alive.
   - **Deriver**: an ended context is refused with an error matching its own,
     and no handle. Each derived handle is alive, of the requested size and
     of the parent's backend, and is destroyed cleanly. The same info derives
     the same material and different info different material, compared
     through `ByteAccess` or, failing that, by one `AEAD` opening what the
     other sealed. If either comparison cannot be made that way, the
     capability is refused as unchecked.
   - **crypto.Signer**: signatures verify against `Public()`: ECDSA over
     SHA-256; RSA PKCS #1 v1.5 and PSS over SHA-256; Ed25519. Any other
     public key is refused as unchecked.
   - **crypto.Decrypter**: an RSA-OAEP SHA-256 ciphertext to `Public()`
     decrypts to the message, and a tampered one is refused. A non-RSA public
     key is refused as unchecked.
   - **AEAD**: `Seal` appends to dst and adds at most `Overhead` bytes;
     `Open` appends the plaintext to dst; a wrong-length nonce is
     `ErrInvalidNonce` for both; a flipped bit or different additional data
     is `ErrAEADAuthentication` with no plaintext.
   - **Attester**, on the backend or a case: the evidence has a `Format` and
     `Data`, and differs for different nonces; 1- and 64-byte nonces are
     accepted, an empty or 65-byte nonce is refused, never truncated; an
     ended context is refused with an error matching its own. Evidence for a
     nonce passes `Config.VerifyEvidence` against that nonce and fails it
     against another; with no `VerifyEvidence` the capability is refused as
     unchecked, because evidence that merely differs between calls need not
     bind the nonce.
   - **Importer**: the source is wiped on success, on invalid options (a nil
     option, `ErrInvalidImport`; a wrong AES-256-GCM key length, `ErrInvalidImport`
     or, when no case imports an AES-256-GCM key, a `*CapabilityError` for
     `CapabilityImport`) and on
     an ended context (an error matching its own). None of these refusals
     returns a live handle; the seam does not require the handle to be nil,
     so a dead one passes, and any handle a refusal returns is destroyed. An
     imported case's handle meets its purpose's contract: its `Size` is the
     material's; a `PurposeMaterial` handle has `ByteAccess`, any other has
     `ByteAccess` or `AEAD`; `ByteAccess` holds the material; an AES-256-GCM
     `AEAD` reports `Overhead` 16 and `NonceSize` 12 (or 0) and, at 12, opens
     what an in-process GCM sealed with the imported key. An `AEAD` handle
     without `ByteAccess` that is not such a key with a 12-byte nonce, so the suite cannot see its
     material, is refused as unchecked.
   - **Sweeper**: under a nil and an ended `ctx`, with one handle of every
     case live, `Sweep` returns 0 and nil, every handle is destroyed as item 4
     requires (`IsAlive`, `Size` and every error-returning method), and a
     second `Sweep` returns 0 and nil again. With a `ByteAccess` handle's
     borrow held open, `Sweep` under a nil and an ended `ctx` returns within
     2 seconds, counts the held handle, leaves its material intact, and a
     later `Sweep` destroys it. When no case claims `CapabilityBytes` there is
   no borrow to hold: that probe does not run, and the suite leaves a note on
   `Logf` instead of a finding.
   - **Confiner**: `ConfinesProcess` gives the same answer every time.
   - **Prober**: `Rank` gives the same answer every time, and `Probe` gives
     one verdict, nil or an error, under the run context and a nil one,
     called again and from 32 goroutines at once, without panicking. Whether
     the verdict matches the host is the backend's own test.
6. **Concurrent use**, for every case. 32 goroutines, released together from
   a start barrier, run every operation the handle has, `Size`, `IsAlive`,
   `Backend` and, on a `Freezer`, `Freeze` included, while `Destroy` lands,
   and each again after it returns. `Destroy` is called once an operation is
   under way: with `ByteAccess`, one `WithBytes` borrow is held open from the
   `Destroy` call until `Destroy` returns, for at most 20 ms, and a `Destroy`
   that returns while that borrow is still open is a failure: `Destroy` waits
   out in-flight borrows. Destroy is judged by the lifecycle rule above, no
   operation returns an error other than `ErrEnclaveDestroyed`, `Size` is the
   live size or 0, `Backend` is the backend under test, and no borrow sees
   bytes other than the material, such as wiped or freed memory. Once
   `Destroy` has returned nil, each goroutine's last pass checks the destroyed
   state of item 4, `IsAlive`, `Size` and `Backend` apart from the
   error-returning methods. Run it under `-race`.
7. **Residue** (Linux, [internal/memscan](../../internal/memscan/memscan_linux.go)),
   for every case that claims `CapabilityBytes`. A sweep reads the process's
   readable mappings except a read-only view of a file on disk, the kernel's
   `[vvar]`, `[vvar_vclock]` and `[vsyscall]`, and guard pages. A locked copy of the material is
   the needle. A control sweep with the handle alive must find the material
   outside the needle. After `Destroy`, a second sweep must find it nowhere. A
   backend that claims `CapabilitySweep` is measured again on a fresh handle
   ended by `Sweep` instead of `Destroy`. If the platform has no sweep, the
   control misses, either sweep fails, locked memory for the needle is
   unavailable, the material is under 16 bytes, or the
   material is one repeated byte (a needle that would match any fill), the
   result is a `*NotMeasuredError`. The result is a `*PropertyError` for
   residue when:
   - `Config.New` or the case's `New` or import returns an error or nil, or the
     backend of an imported case is not an `Importer`;
   - for an imported case, locked memory for the import source is unavailable:
     raise `RLIMIT_MEMLOCK` first;
   - copying the material into the needle fails, such as when `WithBytes`
     returns an error;
   - `WithBytes` lends a view whose length is not `Size`: the case is not
     swept, and the finding gives both lengths;
   - `Destroy` returns an error, or `Sweep` returns anything but 0 and nil: the
     second sweep does not run;
   - the second sweep finds the material.

   None of these stops the sweep of a later case. A handle without
   `ByteAccess`, or a backend that is not a `Sweeper`, ends its measurement
   with no residue finding: item 3 reports the false claim. With
   `SkipResidueSweep` set the sweep does not
   run at all, even where it could, and one note goes to `Logf`.

## What `CheckRefusal` checks

Each bold name is the `Property` of the `*PropertyError` it reports. It runs
once, in this order, and stops before `New` if `ctx` has already ended.

1. **refusal-new**: `New` refuses: it returns an error and a nil interface
   (a typed nil inside the interface is a finding), and does not panic.
2. **refusal-probe**: if `Probe` is set and `ctx` is still live, `Probe`
   returns an error and does not panic. A panic is a finding even after
   `ctx` ends; any other result after `ctx` ends is the abort.
3. **refusal-typed** and **refusal-step**: each refusal is one `Step` accepts,
   and the step it names is not empty.
4. **refusal-budget**: the process allocator, its limit and its reservations
   are the same after `New`, and again after `Probe`, as before. Each call is
   measured on its own. The baseline reads the installed allocator without
   installing one, so the check never fixes the allocator a later
   `SetAllocator` needs; a `New` that installs it is a finding. An installed
   budget that cannot be read is a `*BudgetNotMeasuredError`, never a pass.
5. **refusal-registration**: the registered backend names are the same after
   the refusals as before.

An ended `ctx` adds an `*AbortedError` to the findings.

## FIPS 140-only toolchains

The AES-256-GCM check in item 5 (**Importer**) builds an in-process
`cipher.NewGCM` from the imported key and seals with a nonce the suite
supplies, to prove the handle holds that key. Under a toolchain that enforces
FIPS 140 mode (`GODEBUG=fips140=only`), `cipher.NewGCM` refuses
caller-supplied nonces, so the suite builds the comparison itself: it seals
through the handle and checks the ciphertext body against the imported key's
AES-CTR keystream from GCM's second counter block (J0+1, counter value 2). That still proves the handle
holds the imported key, and nothing panics, so the suite runs as it does without
`fips140=only`. A handle that draws its own nonce (`NonceSize` 0) skips the
comparison and has its constants checked only.

## Cost

Linear in the number of cases: each case builds a handful of handles per
check, plus 32 goroutines for the concurrency check and two scans of the
process's memory (item 7) per residue measurement, one with the handle alive
and one after it ends. The concurrency check
holds one borrow open for at most 20 ms per case.

## Configuration and persistence

None beyond `Config`. The suite persists nothing.

## Test strategy

`backendtest/example_test.go` runs the suite against the locked-memory
backend, which must pass. `backendtest/backendtest_test.go` runs it against
well-behaved fakes, and drives the invalid
config, unchecked capability, aborted run and residue paths.
`backendtest/fake_test.go` holds a deliberately broken fake for each check, and
the check must catch it;
`errors_test.go` covers each error's text, sentinel and unwrapping, and
`errors_contract_test.go` holds every exported error type, bare and wrapped,
to one contract (prefixed text, exactly its own sentinels, `errors.As`,
`Unwrap`) and fails when the package declares an error type or sentinel its
tables lack. `refusal_test.go` drives `CheckRefusal`: a clean refusal passes,
a nil `New` or `Step` is refused, each faulty module (one that constructs,
panics, returns an untyped or stepless error, registers, or moves or leaks
budget in `New` or `Probe`) is caught under its property, an unreadable
budget is `ErrBudgetNotMeasured`, an ended context aborts, and, in a
re-executed child, the check neither installs the process allocator nor hides
a `New` that does. `residue_test.go` proves the residue check plants no copy
of the material of its own, `residue_view_test.go` that it reports a view
whose length is not `Size`, and `guardpages_test.go` that its note reports
the kernel guard pages each sweep skipped.
`import_purpose_test.go` runs backends that import only some purposes, which
pass. `secretmem_linux_test.go` runs the suite against the `memfd_secret`
backend, with the residue sweep waived because `/proc/self/mem` cannot read its
pages, and `secretmem_unsupported_test.go` checks that the constructor refuses
where the platform has no such backend.
`frozenhead_unix_test.go` and `frozenhead_windows_test.go` map, per platform,
the pages of the fake whose `Freeze` protects only the first. `make test-backend-conformance` (the `backendtest` package's `make test-backendtest`)
runs them and `make coverage-backendtest` holds the package to the coverage
floor. `make integration-test-backend-conformance` selects the integration
tests named `TestBackendConformance_` in
`test/integration/enclave/backend_conformance_test.go`: the `Allocator`
passes, a backend that under-claims a capability is a finding, and an invalid
config is refused.

### The arm-trustzone harness

`make integration-test-arm-trustzone` runs the arm-trustzone conformance tests,
`TestBackendConformance_OnOPTEE` and `TestKeyProtectorConformance_OnOPTEE` in
`backends/armtrustzone/conformance_optee_test.go`, against the backend on
OP-TEE. The backend and its design are in
[backends/architecture.md](../backends/architecture.md#arm-trustzone). The tests are
built only with the `optee` tag, so no other run compiles them,
`make integration-test-backend-conformance` included. The target compiles
`backends/armtrustzone` with `go test -c -tags=optee` as a static linux/arm64
test binary (`CGO_ENABLED=0`) in the toolchain image
(`scripts/in-toolchain-image.sh`) into the checkout's ignored
`bin/optee/armtrustzone.test`. `scripts/optee-fixture.sh harness` then copies
it into a fresh share directory and runs the pinned checkout's
`make optee-run OPTEE_SHARE=<dir> OPTEE_GUEST_CMD=<binary>`, in the
[prebuilt image](#fixture-image-contract) when `OPTEE_FIXTURE_IMAGE` is set
and on the host otherwise. The guest runs `TestBackendConformance_OnOPTEE`
and `TestKeyProtectorConformance_OnOPTEE`, then the `BenchmarkOpenUseClose`
and `BenchmarkAccess` benchmarks, with `GO_ENCLAVE_OPTEE_ENDPOINT` (default
`/dev/tee0`, the guest's TEE device) and `GO_ENCLAVE_OPTEE_SEAL` set, and `optee-run`'s status, the binary's, is the target's. It refuses
while `TRUSTED_FIRMWARE_TAG` is empty, and the script refuses a missing
binary.

- **Fixture.** An aarch64 QEMU virt guest (qemu_v8) running TF-A, OP-TEE OS
  and Linux, with the trusted application (the tfw TA, UUID
  `23751b49-3a76-4e49-b63c-e5853742fa1f`) and `tee-supplicant` started at
  boot. Its `make optee-run` mounts `OPTEE_SHARE` at `/mnt/host` in the guest
  and runs `OPTEE_GUEST_CMD` there. It is a test fixture, not a Go import, and
  it runs in another process, so it cannot register anything in the test
  binary's registry.
- **Pin.** `scripts/tool-pins.sh` pins the fixture release as
  `TRUSTED_FIRMWARE_TAG` and `TRUSTED_FIRMWARE_COMMIT`, the commit the tag
  peels to. A checkout at any other commit, or with modified tracked files, is
  refused: a moved tag is never followed. The tag and commit move together.
- **Prebuilt image.** `OPTEE_FIXTURE_IMAGE`, also pinned in
  `scripts/tool-pins.sh` by manifest digest, is a public image that holds the
  pinned checkout with the stack already built (see the
  [contract](#fixture-image-contract)). With it set, the harness runs inside
  the image and never builds the stack. This is the route CI uses, and the
  simplest one for a backend author.
- **Building on the host.** With `OPTEE_FIXTURE_IMAGE` empty, the script clones
  the pinned release from `TRUSTED_FIRMWARE_URL` (empty refuses) into
  `TRUSTED_FIRMWARE_CACHE` and builds there. A build is several GB and tens of
  minutes, and needs Python 3 with cryptography and pyelftools, ninja, meson,
  glib, pixman and the OpenSSL headers. `make optee-fixture-check` boots that
  fixture and runs its own xtest and TA checks, with no go-enclave code, to
  prove the fixture works before the backend is tested on it.
- **Registration.** The registry is per process. The test registers the
  backend in its own binary with `enclave.Register(Connector{})` and finds it
  with `enclave.Lookup`. The root's optee-tagged harness,
  `test/integration/enclave/arm_trustzone_test.go`, is not run by the target:
  the root `go.mod` never requires the nested module, so nothing can register
  the backend in that binary, and its conformance test can only refuse: with a
  `*backendtest.EndpointError` when `GO_ENCLAVE_OPTEE_ENDPOINT` is empty, and
  otherwise with a `*backendtest.RegistrationError` (`ErrNoRegistration`).
- **What it asks of the backend.** The registered backend has
  `Connect(endpoint string) (enclave.Backend, error)`, and `Config.New` calls it
  for a fresh backend per check. The connected backend claims
  `CapabilityProbe`, behind the TA's GET_INFO command (0x1), and
  `CapabilitySweep`. Its one handle case,
  `rng`, is `Random(ctx, 32)`: a `CapabilityBytes` handle filled by the TA's
  rng command (0x2). `TestKeyProtectorConformance_OnOPTEE` runs the provider
  suite (`providertest.TestProvider`, `ModePerOperation`) against
  `(*Backend).KeyProtector()`, which uses the TA's SEAL and UNSEAL commands
  (0x3 and 0x4), on the same fixture. No error code alone shows that a TA
  lacks SEAL, so the fixture declares it in `GO_ENCLAVE_OPTEE_SEAL`, and the
  test skips only when that is `absent:v0.4.2-alpha` (the pinned release
  known to lack SEAL) and SEAL answers `TEE_ERROR_NOT_SUPPORTED` or
  `TEE_ERROR_BAD_PARAMETERS`. Empty or `required` fails on any SEAL error,
  and any other value fails. The target's default, empty, makes
  `scripts/optee-fixture.sh` pass `absent:<TRUSTED_FIRMWARE_TAG>`; `required`
  turns the skip into a failure. The decision table is in
  [SEAL on the pinned TA](../backends/engineering.md#seal-on-the-pinned-ta).
- **Fails, never skips.** An empty `GO_ENCLAVE_OPTEE_ENDPOINT` is a
  `*backendtest.EndpointError` (`ErrNoEndpoint`). A failed registration or
  lookup, or a backend without `Connect`, fails the test. A skipped run would
  look like a pass. The `KeyProtector` test's one skip, above, is for the
  pinned release declared without SEAL; every other failure of it fails.

### Fixture image contract

The image named by `OPTEE_FIXTURE_IMAGE` holds what `make optee-run` needs to
boot without building:

- the fixture checkout at `/opt/go-enclave/trusted-firmware/<tag>`, at
  `TRUSTED_FIRMWARE_COMMIT`, with its `.git` directory and no modified files;
- the built stack (QEMU, TF-A, OP-TEE OS 4.11.0 and the Linux guest), with
  `tee-supplicant` and the tfw TA installed in the guest;
- the host tools the build checks for, and a default user of UID and GID 1000.

The harness copies the checkout into the container at `/src` rather than
bind-mounting it, so the copy is owned by UID 1000. A new fixture pin needs a
new image: the image and the `TRUSTED_FIRMWARE_*` pins move together.

## Observability

`Config.Logf` receives a note for each measurement the config allowed to be
skipped, for each residue sweep that ran (the mappings that held the material
and the guard pages it skipped), for a skipped `Sweeper` held-borrow probe,
and for a refused release of the residue check's own enclave. Log the result of `TestBackend` with `t.Fatal(err)`: `FindingsError`
prints one finding per line.
