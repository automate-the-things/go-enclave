# Contributing to go-enclave

Thank you for helping. This page covers building and testing a change,
changelog fragments and the naming rule. Releases are cut by a maintainer, and
a green push to `main` that changes more than documentation is also published as
an `-alpha` pre-release of the root module, as
[docs/build-and-release/engineering.md](docs/build-and-release/engineering.md) describes.

To report a security issue, do not open an issue or a pull request. Follow
[SECURITY.md](SECURITY.md).

## Requirements

- Go 1.27.5 or later.
- git, make, bash, curl and xz. `make` downloads shellcheck with curl.
- A C compiler (gcc or clang): `-race` needs cgo.
- python3, for `make lint-gates`.
- Linux to run the tests. The BSDs and Windows are build-only
  ([test status](docs/memory-enclave/engineering.md#test-status)).
- Docker, for the integration suite and the devcontainer targets.
- `jq`, for `make check-scripts` and `make lint-gates`.
- `swtpm` and `swtpm-tools`, only for `make integration-test-tpm`.

The analysis tools (golangci-lint, gosec, govulncheck, actionlint,
cyclonedx-gomod, trivy, shellcheck) are pinned by version in
`scripts/tool-pins.sh`, trivy and shellcheck also by SHA-256. `make`
uses a verified copy on `PATH`, or installs the pinned version into
`bin/tools/`. The devcontainer's `toolchain` image carries Go and every pinned
tool. The build, the unit tests, `make lint` and `make lint-gates` run in it
offline. The vulnerability scans, trivy and `make deps-check` need the network,
so they do not run under `make docker-run`:

```sh
make docker-run CMD='make test'
```

Run it from a clone ([below](#get-the-source)). It builds the images first.
The container sets its own locked-memory limit, but it shares the host's
kernel, which must meet the [prerequisites](#unit-test-prerequisites).

## Get the source

```sh
git clone https://github.com/jeremyhahn/go-enclave && cd go-enclave
```

## Unit-test prerequisites

The unit suite allocates real locked memory and has no skip guards. A short
`RLIMIT_MEMLOCK` fails the suite at startup. Each other prerequisite fails the
tests that need it; none skips. It needs:

- a soft `RLIMIT_MEMLOCK` of at least 2 MiB, or unlimited. With
  `CAP_IPC_LOCK`, the hard limit must also be at least 2 MiB, because the
  fault-injection tests drop the capability and then raise the soft limit to
  the hard one. Raise it with `ulimit -S -l 2048`, or `--ulimit memlock=…` for a
  container;
- a readable `/proc`;
- permission to lower its own resource limits, and a hard `RLIMIT_CORE` above
  0, so the hardening test can see it lowered (`--ulimit core=…` for a
  container; the devcontainer sets 1048576);
- `memfd_secret` enabled and not filtered: on by default from Linux 6.5, not
  turned off with `secretmem.enable=0`, and not blocked by seccomp or an LSM
  (Docker's default seccomp profile allows it), with memlock headroom for its
  pages. The integration suite needs the same `memfd_secret`;
- Linux 6.15 or later, or a kernel with the same features backported:
  `madvise(MADV_GUARD_INSTALL)` (Linux 6.13) and the `PM_GUARD_REGION` bit in
  `/proc/self/pagemap` (Linux 6.15). The live guard-region test in
  `internal/memscan` installs a real guard region; on an older kernel it fails,
  and does not skip, with a message naming the kernel it needs. A container
  shares the host kernel, so `make docker-run` does not lift this requirement:
  the host must run such a kernel.

Check them in the shell that runs the tests:

```sh
ulimit -Sl; ulimit -Hl        # KiB: 2048 or more each, or unlimited
ulimit -Hc                    # not 0
test -r /proc/self/status && echo proc ok
uname -r                      # 6.15 or later
cat /proc/cmdline             # no secretmem.enable=0
```

`ulimit -l` cannot raise the soft limit past the hard one without privilege.

## First test run

Run the root package first, then everything:

```sh
make test-enclave
make test
```

## Make targets

| Target | What it does |
|---|---|
| `make test` | Unit tests with `-race` across `-cpu=1,2,8`, then the backend modules' unit tests |
| `make coverage` | The same run with coverage. Fails when any root-module package is below 90%; the backend modules' tests run with no floor |
| `make coverage-report` | An HTML report at `coverage/coverage.html`, with no threshold |
| `make test-fips` | Build and test the root module under `GODEBUG=fips140=only`, with `GOFIPS140=v1.26.0` and again with `GOFIPS140=latest` ([FIPS 140-3](docs/sealing/engineering.md#fips-140-3)) |
| `make test-runtimesecret` | Unit tests built with `GOEXPERIMENT=runtimesecret`, which turns on key-schedule erasure |
| `make bench` | Benchmarks with allocation counts |
| `make lint` | gofmt, golangci-lint (vet, staticcheck, gosec), actionlint and shellcheck |
| `make security` | golangci-lint, gosec and govulncheck (each of those two also built with `GOEXPERIMENT=runtimesecret`), `go mod verify` and trivy |
| `make vuln` | govulncheck |
| `make build` | Compile every package of the root module |
| `make cross-build` | Compile, vet and link the test binaries for every supported GOOS/GOARCH, including 32-bit and `android/arm64`; build and vet the root module for `ios/arm64`; check that js, wasip1 and plan9 fail with the named error |
| `make lint-gates` | The repository's own checks in `build/ci/buildgates` and beside it: action pins and the feature map, releasability (no tracked file names a private host, address or path, or is per-machine or tool state), changelog assembly, the release and tooling scripts, the toolchain-image script's CPU cap, the project scripts, the integration-test runner, the fuzz runner, the CI template's carried Python suites and the licence check (`make licence-check`: every dependency's licence is on `docs/licence-allowlist`) |
| `make verify-pr` | The checks a branch passes before its pull request opens: gofmt, golangci-lint from the merge base, `make changelog-check` (`changelog.d/` against `docs/SPEC.md`), the workflow suites when the diff touches `.github/` or `testdata/*-tests.*`, the coverage floor on each root-module package new since the merge base, `go test -race` on each touched package, `make check-buildgates` and `make check-releasability`, and the test suite of each changed script, all against `VERIFY_BASE` (default `main`) |
| `make ci-fast` | Lint, the security scans, trivy, coverage, `make test-runtimesecret` and the builds, without Docker. It does not run `make test-fips` or all of `make lint-gates` |
| `make ci` | `make ci-fast`, then the integration suites (Docker). A pull request must pass CI Gate; run `make verify-pr` before opening it |
| `make help` | The documented targets and variables |

Run the package or feature you are changing, not the whole suite:

| Target | Scope |
|---|---|
| `make test-<pkg>`, `make coverage-<pkg>` | One package: `enclave` (the root), `providertest`, `backendtest` or `memscan` (`internal/memscan`) |
| `make bench-enclave` | The root package's benchmarks |
| `make test-<feature>` | All unit tests of the package that holds the feature. A feature is a directory under `docs/` that `scripts/features.map` lists, such as `sealing` or `linux-secretmem` |
| `make test-backend-modules` | The unit tests of `backends/amdsev` (with its untagged kit packages), `backends/inteltdx`, `backends/tpm` and `backends/armtrustzone` |

`TESTFLAGS` on the command line replaces the default test flags
(`-count=1 -cpu=1,2,8 -timeout=900s`); `-race` is kept. Repeat the defaults
you want:
`make test-enclave TESTFLAGS='-count=1 -cpu=1,2,8 -timeout=900s -run=TestSealer'`.

## Integration tests

The integration suite is `test/integration/enclave/`, behind the `integration`
build tag. Its targets run it in the devcontainer. The other targets below run
elsewhere: the TPM target on the host, the arm-trustzone target in the OP-TEE
fixture image, the amd-sev target on an AMD SEV host, and the amd-sev-cloud
target in a cloud provider's guest.

| Target | What it runs |
|---|---|
| `make integration-test` | The whole suite and the user-namespace test |
| `make integration-test-fips` | The whole suite under FIPS 140-3 strict mode, once with `GOFIPS140=v1.26.0` and once with `GOFIPS140=latest` |
| `make integration-test-<feature>` | The tests of one feature only |
| `make integration-test-userns` | The user-namespace test, under a seccomp profile that permits `CLONE_NEWUSER` |
| `make integration-test-tpm` | `providertest`, the blob-length test and the recovery-after-interrupt test against the TPM provider on a throwaway `swtpm`, on the host |
| `make integration-test-arm-trustzone` | `backendtest` and `providertest` against the arm-trustzone backend, in the guest of the pinned OP-TEE fixture image (`make optee-fixture-image` prints it). The pinned release has no SEAL command, so the `providertest` run skips unless `GO_ENCLAVE_OPTEE_SEAL=required`, which makes it fail |
| `make integration-test-amd-sev` | The `amdsev`-tagged `TestAmdSev_` tests of `backends/amdsev/integration`, as root on an AMD EPYC host with SEV: a fresh guest per mode `AMDSEV_GUESTS` lists (`sev`, `sev-es`, `snp`; default `sev sev-es`) and a plain KVM control, with the host refusal and a scan of each guest's QEMU memory for its needle. A listed mode the host cannot run fails the run |
| `make integration-test-amd-sev-cloud` | The amd-sev-snp conformance (`TestAmdSev_CloudGuestConformance`) in a cloud provider's SEV-SNP guest. No provider is supported yet, so it fails saying so |

Every integration test is named with its feature's prefix, such as
`TestSealing_` or `TestLinuxSecretmem_`, and `scripts/features.map` maps each
feature to its prefix and source files. A new `docs/<feature>/` directory needs
a line there, or `make lint-gates` fails. Which test covers which feature is
listed in [test/integration/COVERAGE.md](test/integration/COVERAGE.md).

## Changelog fragments

Do not edit `CHANGELOG.md`. A change that callers can see adds or edits one
fragment, `changelog.d/<feature>.md`, where `<feature>` is the feature's name
in the [SPEC](docs/SPEC.md) feature table, the same as its `docs/<feature>/`
folder where it has one. Every pull request on that feature edits the same
fragment. The release folds the fragments into `CHANGELOG.md`.

A fragment holds one or more entries under Keep a Changelog headings (`###
Added`, `### Changed`, `### Deprecated`, `### Removed`, `### Fixed`,
`### Security`):

```markdown
### Added

- **linux-secretmem**: `NewSecretMemory` returns a backend whose pages are memfd_secret memory. ([#123](https://github.com/jeremyhahn/go-enclave/issues/123))
```

- Write the outcome for a caller in at most two sentences, and link the
  issue. The issue and the pull request carry the detail; the entry lists no
  files and describes no mechanism.
- Mark a breaking change under `### Changed`, start the entry with
  `**BREAKING** <feature>:`, and link the migration note in
  [docs/README.md#upgrading](docs/README.md#upgrading). The migration steps
  live there, not in the changelog: add them under
  `### Unreleased (from <previous version>)` in its Upgrading section (open
  that heading if it is not there yet). The release commit renames it to the
  version, and a release whose section holds a **BREAKING** entry without its
  own Upgrading heading is refused.
- CI, workflow, lint, test-only, refactoring and docs-only changes get no
  entry, nor does anything that changes nothing for callers. A raised
  minimum Go version, a security fix, a dependency change that affects
  consumers and a change of supported platforms do get one.
- `make verify-pr` prints a note when shipped Go code changes with no
  fragment; it does not fail, and a change callers cannot see says so in the
  pull request body.

## Naming

The types describe their mechanism, locked memory, and not their contents. Do
not introduce `Secret`, `SecureString`, `SecureBytes` or `ProtectedBuffer`
synonyms.

## Nested modules

`backends/amdsev`, `backends/inteltdx`, `backends/tpm` and
`backends/armtrustzone` are Go modules of their own. Each
requires a released version of the root module, and the root never requires
them, so the root module keeps a single dependency. Do not add a `replace`
directive or a `go.work` file; the Makefile sets `GOWORK=off`.
