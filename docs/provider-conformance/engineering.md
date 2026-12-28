# Provider conformance — engineering contract

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Exported surface

Package `providertest` (import path `github.com/jeremyhahn/go-enclave/providertest`).

| Identifier | Contract |
|---|---|
| `TestProvider(ctx context.Context, cfg Config) error` | Runs the suite. `nil` = every property was measured and held, except those `cfg` explicitly relaxed and the forged-blob check of a provider that sets neither `PublicKey` nor `Forge`, which leaves only a note on `Logf`. `ctx` must not be nil: with a valid `cfg`, a nil `ctx` panics. |
| `Config.New func() (any, error)` | Returns a fresh provider. Called twice by the mode-pairing check (once per mode) and once by each other check that runs: up to 2 + 10 + 3 = 15 times when both modes are claimed. Nil or typed-nil results are failures. Instances need not be independent. |
| `Config.Modes []enclave.Mode` | The modes the provider **claims**. Must be non-empty and valid. Checked in both directions. |
| `Config.SkipResidueSweep string` | Non-empty reason skips the residue sweep and accepts retention by copy as unmeasured; echoed to `Logf`. Empty, an unmeasurable sweep returns `ErrNotMeasured`. |
| `Config.SingleUseRoot string` | Non-empty reason relaxes the two `RootUnsealer` checks that need a second `UnsealRoot` call: the full-width-write and same-root proof is not taken and the destination spy is not run, so root-destination retention is unmeasured; echoed to `Logf`. |
| `Config.PublicKey bool` | Declares that `Protect` needs no secret (an RSA-OAEP, ECIES or HPKE wrap). Without `Forge`, the forged-blob check is unmeasured: `ErrNotMeasured` unless `SkipForgery` accepts that. Requires `ModePerOperation`. |
| `Config.Forge func(p enclave.KeyProtector, key []byte) ([]byte, error)` | The attacker: a blob wrapping `key` built only from `p`'s public material. `Unprotect` must refuse it as `ErrSealedAuthentication`. Runs whether or not `PublicKey` is set, unless `SkipForgery` is. Requires `ModePerOperation`. |
| `Config.SkipForgery string` | Non-empty reason skips the forged-blob check; echoed to `Logf`. |
| `Config.Logf func(format string, args ...any)` | Receives what was measured, skipped and why. Pass `t.Logf`; nil discards the notes. |
| `ErrInvalidConfig` / `*ConfigError{Field, Reason}` | `cfg` cannot be run (`New` nil, `Modes` empty or invalid, `PublicKey` or `Forge` without `ModePerOperation`); no provider was tested. Returned bare, not in a `*FindingsError`. |
| `ErrAborted` / `*AbortedError{Cause}` | `ctx` ended before the run finished; unwraps to `ctx.Err()` and renders as `ErrAborted`'s text, `": "` and `Cause`. Never a pass. |
| `ErrNotMeasured` / `*NotMeasuredError{Property, Reason}` | A property could not be measured (residue sweep off Linux, without locked memory, or blind; a `PublicKey` provider without `Forge`; an `UnsealRoot` check whose locked destinations this host could not allocate) and `cfg` did not accept that, which it cannot for the `UnsealRoot` destinations. Neither a pass nor a provider defect. |
| `*PropertyError{Property, Detail}` | One failed assertion; several can share a `Property`. Walk them via `FindingsError.Findings`. |
| `*FindingsError{Findings}` | What `TestProvider` returns when the run found anything: every `*PropertyError`, `*NotMeasuredError` and `*AbortedError`, in order. `errors.Is`/`errors.As` reach each through `Unwrap() []error`. |

## Properties checked

| Property (as reported) | Mode | Evidence the suite collects |
|---|---|---|
| mode/interface pairing | both | The provider must implement each claimed mode's interface (and `NewSealer` must accept it through `WithKeyProtector`/`WithRootUnsealer`), and must NOT implement an unclaimed mode's. |
| Protect/Unprotect round trip | per-operation | Recovers the key (exact compare); `Protect` does not mutate its input; the blob is not empty and contains no run of 8 consecutive key bytes. |
| Unprotect leaves the blob it is handed unchanged | per-operation | Compares the blob with a copy taken before the call, after a successful `Unprotect` and after one with a wrong-length destination, accepted or refused; a second `Unprotect` of the same blob must recover the key. |
| Protect does not retain the caller's key slice | per-operation | Spy |
| Unprotect does not write into a destination the caller has finished with | per-operation | Spy, with populated-destination control; the later call's destination must hold its own key |
| a later provider call does not disturb an earlier destination | per-operation | Spy; the later call's destination must hold its own key |
| a blob this provider did not produce is refused | per-operation | Nil, empty, truncated, extended, random and a sample of bit-flipped blobs must fail as `ErrSealedAuthentication`; the destination must hold no run of 8 consecutive key bytes afterwards. |
| a destination of the wrong length is an authentication failure | per-operation | Destinations of 0, 31 and 33 bytes must fail as `ErrSealedAuthentication` and hold no run of 8 consecutive key bytes afterwards. |
| a blob forged from the provider's public key is refused | per-operation | The blob `Config.Forge` builds must fail as `ErrSealedAuthentication`, leaving no run of 8 consecutive key bytes in the destination. Unmeasured for a `PublicKey` provider without `Forge`; not run for one that declares neither. |
| Protect and Unprotect refuse a context that has already ended | per-operation | Already-canceled and already-expired contexts; error must match that context's error, not `ErrSealedAuthentication`; `Protect` must not mutate the key; a refused `Unprotect` must leave no run of 8 consecutive key bytes in the destination; a later `Unprotect` of the same blob with a live context must recover the key. |
| Protect and Unprotect are safe for concurrent use | per-operation | 8 goroutines released together, each running 4 round trips with keys of its own on one provider; every call must succeed and recover its own key. Not run once a spy caught writes into a returned destination, which would race with it. |
| no copy of the key is findable in the process after Unprotect returns | per-operation | Residue sweep for the whole 32-byte key and each 16-byte half (Linux; unmeasured is `ErrNotMeasured` unless skipped with a reason; limits below) |
| UnsealRoot writes a root across the whole destination | root-key | Two calls into destinations with different fills must give the same root; the root is not a placeholder (not all-zero, not constant). With `SingleUseRoot`, one call: the destination must not still hold its whole fill, and the root is not a placeholder |
| UnsealRoot does not retain the caller's destination | root-key | Spy with control (the first call wrote a non-zero root): a later call does not overwrite or zero an earlier destination, nor write one the caller wiped (needs a second and a third call) |
| UnsealRoot refuses a context that has already ended, and consumes nothing | root-key | Ended contexts must fail with that context's error; the destination must hold no run of 8 consecutive bytes of the root a later live call returns; that later call must succeed |

## Contract versus evidence

The provider's **contract** is what the seam requires
([sealing/engineering.md](../sealing/engineering.md#provider-contract)): retain
nothing, write nothing on a refused call, refuse every forgery, honor the
context. The suite collects **evidence** for that contract, sampled and
heuristic in places, so a pass is weaker than the contract:

- **"No key material in the destination"** is checked as "no run of 8
  consecutive bytes of the expected key" (`containsRun`). A provider that writes
  shorter fragments, or transformed key bytes, is not detected.
- **Tamper refusal** is checked for a fixed set of malformed blobs and a bounded
  sample of single-bit flips, not every forgery.
- **Forgery refusal** is checked only with the blob `Config.Forge` builds, so
  the evidence is as strong as that hook. The tamper cases cannot stand in for
  it: a bare public-key wrap (RSA-OAEP, ECIES) refuses every malformed blob
  through its padding or tag, yet opens a well-formed one an attacker encrypted
  to the public key. The suite cannot tell a public-key provider from a
  secret-keyed one, so it relies on the author's `PublicKey` declaration; an
  undeclared public-key provider without `Forge` passes with forgery
  unchecked.
- **Concurrency** is checked by output, on the overlap the scheduler produces
  in 32 round trips from 8 goroutines. A race that needs other timing or more
  load is not detected; `go test -race` adds a data-race probe for state the
  provider touches from Go.
- **The residue sweep** searches, at one moment, every readable mapping in
  `/proc/self/maps` that can hold a runtime copy, for the whole 32-byte key and
  for each of its 16-byte halves, excluding the needle's own mapping: anonymous mappings (named or not), every
  writable mapping (private or shared, file-backed or `/dev/zero`), and memfd,
  `/dev/shm`, SysV and unlinked (`(deleted)`) mappings whatever their
  permissions. It skips unreadable mappings and read-only views of files still
  on disk (program text and rodata), and never reads `[vvar]`,
  `[vvar_vclock]` or `[vsyscall]` (`kernelMapping`). An `EIO` on a page marked as a guard region is stepped
  over (`skipGuard`). Any other read error ends the whole sweep with an
  `*UnreadableMappingError`
  ([internal/memscan](../../internal/memscan/memscan_linux.go)); the sweep is
  relisted from `/proc/self/maps` and retried a bounded number of times, a hit
  any attempt made is still a finding, and if every attempt fails the property
  is recorded as not measured ([residue.go](../../providertest/residue.go)),
  not passed. It cannot see a partial copy that holds neither half whole, or a copy
  in another form (encoded, reversed, interleaved). A copy kept in a heap slice,
  map value, `sync.Pool`, channel buffer, string, a parked goroutine's stack,
  an anonymous private or shared mapping, or a second memory enclave is found;
  `TestSuiteCatchesEachRetention` plants each of these. It runs only
  on Linux; a sweep that cannot run, or whose control shows it blind, returns
  `ErrNotMeasured` unless `SkipResidueSweep` accepted that.
- **Context handling** is checked only for contexts that ended before the call;
  cancellation arriving mid-call is not measured.

Deliberately out of scope, because a conforming provider cannot satisfy it:

- **Plaintext in the provider's own memory.** Every real backend decrypts into
  a fresh slice (a TPM2 RSA decrypt, a PKCS#11 wrapper, a cloud KMS HTTP
  response body), so the suite requires the transient be wiped, not that it
  never exist. Key expansion inside `crypto/aes` falls under the
  validated-module carve-out.
- **Refusing another instance's blob.** A device-backed provider shares its key
  across instances, so a blob from a second instance genuinely is its own.
- **A residue sweep for the root.** A `RootUnsealer` legitimately retains the
  root (`SoftwareProvider` holds it in a locked enclave), so only
  `KeyProtector` is swept.

The spy is the primary instrument and the residue sweep corroborates it. The
sweep is the only one that sees a retained copy, but a negative from it is
weak: bytes that transit a stack local can be stranded on a freed old stack by
stack growth, out of any wipe's reach, and a sweep whose scan buffer is not
wiped finds its own copy of the needle. The sweep therefore wipes the prefix of
its scan buffer it requested from `ReadAt` after every mapping (not the whole
1 MiB buffer, which is too slow under the race detector), sweeps
kernel-named anonymous mappings such as `[anon: Go: heap]`, and keeps the
needle only in locked memory so the suite never plants a heap copy itself.

`UnsealRoot` writing the whole destination is proved exactly: two calls into
destinations pre-filled with different canaries must agree, so every byte was
written. That equality also requires a root to be deterministic within an
instance, so two Sealers over one device hold the same root. A provider that
can unseal only once sets `SingleUseRoot`, since the seam guarantees only that a
Sealer calls `UnsealRoot` at most once.

The harness itself never copies a provider's root onto the ordinary heap.
Against a real device `UnsealRoot` hands back that device's actual root key, so
every destination, comparison snapshot and control the root checks use is a
locked enclave, borrowed across each check's observation window and destroyed
afterwards. The one exception is the destination of an ended-context call the
run may abandon: it can outlive the check, so it is an ordinary buffer holding
the caller's canary — root material appears there only if the provider broke
the contract, which is what that check reports. It is wiped by whichever side
owns it last: the check once the call has returned, or the abandoned call's
own goroutine once the provider returns, never under a running provider.

## Invariants

1. **An ended run is never a pass.** It returns an error matching `ErrAborted`,
   alongside any properties that had already failed while `ctx` was live.
2. **Never a false finding from the run's own context.** A failure recorded
   after `ctx` ended is dropped (the run reports aborted instead).
3. **Calls with an ended context run on their own goroutine**, so a provider
   that never returns from one of them cannot hold a run whose `ctx` is
   bounded; with an unbounded `ctx` it hangs the run. Every other call runs
   inline: a provider that ignores its context and never returns from one hangs
   the run whatever `ctx` is. `go test -timeout` reports both.
4. **No vacuous assertion.** Each spy check proves its setup first; the residue
   sweep proves it can see the needle before it reports a negative, and
   otherwise returns `ErrNotMeasured`.
5. **Fail closed when unmeasured.** A residue sweep that cannot run (non-Linux,
   no locked memory, blind control) returns `ErrNotMeasured`, never `nil`,
   unless `Config.SkipResidueSweep` records why that is accepted; so does a
   `PublicKey` provider without `Forge`, unless `Config.SkipForgery` does. An
   `UnsealRoot` check whose locked destinations this host could not allocate
   returns it too, and no `Config` field accepts that.
6. **A provider panic is not a finding.** The suite recovers no panic, so one in
   a provider call ends the test process. A caller can recover it only when the
   call ran on the caller's goroutine, not in the concurrency or ended-context
   goroutines.

## Error semantics

| Return | Meaning | Caller action |
|---|---|---|
| `nil` | Every property was measured and held, except those `cfg` relaxed and an undeclared provider's forged-blob check | Read `Logf` output for what was relaxed. |
| matches `ErrInvalidConfig` | `New` nil, `Modes` empty or invalid, `PublicKey` or `Forge` without `ModePerOperation` | Fix the test harness. |
| matches `ErrAborted` | Run incomplete | Re-run with a longer deadline; inspect any `*PropertyError` among the findings. |
| matches `ErrNotMeasured` | A property could not be measured | Run on Linux with locked memory, or set `SkipResidueSweep` with the reason it is acceptable; for a `PublicKey` provider set `Forge`, or `SkipForgery` with the reason. An `UnsealRoot` check whose locked destinations this host could not allocate (up to four locked pages of data at once) is accepted by no `Config` field: raise `RLIMIT_MEMLOCK`. Inspect any `*PropertyError` among the findings. |
| `*PropertyError`s in the `*FindingsError` | Provider violates the seam. | Fix the provider. |

Every sentinel and error type is declared in
[errors.go](../../providertest/errors.go). `AbortedError` matches its sentinel
and unwraps to `Cause`. A run's findings are one `*FindingsError`; the package
builds no `errors.Join`.

## Configuration and persistence

Only `Config`. Nothing persisted.

## Test strategy

The suite is itself tested in `providertest` against `SoftwareProvider` (which
must pass) and against deliberately defective providers (which each property
must catch), so a check that cannot fail is found. `make test-providertest` and
`make coverage-providertest` run it alone. In the devcontainer, the enclave
integration suite (`test/integration/enclave/provider_test.go`) runs it against
`SoftwareProvider` with the residue sweep required to run, and in a child with
`RLIMIT_MEMLOCK` at zero, where the sweep must report `ErrNotMeasured`.
`test/integration/enclave/provider_failure_test.go` runs it against defective
providers and configurations: it checks that invalid `Config`s are refused
before any provider runs, that each `KeyProtector` and `RootUnsealer` fault,
a forged blob, an `Unprotect` that changes or spends the blob, and a missing
provider or seam is reported, that an ended run
context aborts the run without also reporting the unmeasured sweep, and that
locked memory too short for the residue sweep or for the root checks'
destinations is reported as not measured.

## Observability

`Config.Logf` is the only output besides the returned error: what was measured,
what was skipped and why (residue sweep, forged-blob check, concurrency check,
single-use root, non-Linux host), and the residue sweep's mapping and guard-page counts.
