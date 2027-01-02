# Public surface stability — user guide

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-29
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

For callers who build on go-enclave, and for authors of out-of-tree providers
and backends: what go-enclave promises to keep stable, from which release, and
how each promise is checked.

## The public surfaces

| Surface | What it is | How its version is named |
|---|---|---|
| Root module | The exported API of `github.com/jeremyhahn/go-enclave` | Semantic versioning; the tag `vX.Y.Z[-pre]` |
| `backends/amdsev` | The exported API of the AMD SEV backend module | Semantic versioning; the path-prefixed tag `backends/amdsev/vX.Y.Z[-pre]` |
| `backends/armtrustzone` | The exported API of the OP-TEE backend module | `backends/armtrustzone/vX.Y.Z[-pre]` |
| `backends/inteltdx` | The exported API of the Intel TDX backend module | `backends/inteltdx/vX.Y.Z[-pre]` |
| `backends/tpm` | The exported API of the TPM 2.0 provider module | `backends/tpm/vX.Y.Z[-pre]` |
| Sealing envelope | The bytes of a sealed value and its wrapped key | [Blob contract v1](../sealing/engineering.md#blob-contract-v1); a new contract is a new number |
| `providertest` | The conformance suite out-of-tree `KeyProtector` and `RootUnsealer` providers build against | Ships in the root module, so it carries the root module's version |
| `backendtest` | The conformance suite out-of-tree backends build against | Ships in the root module, so it carries the root module's version |

Each module has its own tag, and a backend module's release names the root
release it requires in its `go.mod`.

## What you can rely on

**Before the platform's production release of version 1** (today), any surface
may change in any release, a release candidate included, with no
compatibility or migration code. Breaking
changes are marked **BREAKING** in the changelog and carry upgrade steps in
[docs/README.md#upgrading](../README.md#upgrading).

**From that release, the freeze**, for every surface above:

- no removal and no incompatible change within a major version;
- additive change only;
- a deprecation period, stated in the release notes, before anything goes in
  the next major version;
- an upgrade from the previous release, tested in CI;
- a security fix breaks a surface only when no compatible fix exists: the
  project owner approves each case, and the release notes name the break, the
  reason and what to use instead. An approved break must be recorded in a list
  beside this page, with the surface, the exact change, the release, the
  reason, what to use instead and the reference of the approval. A guard
  accepts exactly that change. Until its release an entry that matches no
  difference fails the build; then it stays in the released part of the list as
  the record, for the guards that compare with older releases. The project
  owner approves each entry, and replacing a
  golden sealed blob accepts no break. The list is
  [approved-breaks.json](approved-breaks.json), and the exported-API diff reads
  it; an entry for the sealing envelope, and release notes written from the
  entries, are planned ([#912](../../../../issues/912));
- when a draft standard a surface follows changes, the new form is added beside
  the old one, and both are written and tested until the old one may go.

## How the promise is checked

Four guards check the promise. Only the exported-API diff waits for the
freeze: before it, the diff reports an incompatible change and does not fail
the build on it; from it, the diff fails the build on one. A comparison that
cannot be made, because a release cannot be listed, fetched or loaded, fails
the build before the freeze too. The golden sealed blobs, the consumer check
and the deprecation check fail whenever they find a break, before the freeze
and after it.

1. **Exported-API diff.** Every module's exported API is compared with its
   previous release, and each change is classed compatible or incompatible.
   It runs on every root release tag and on every pull request, except while
   the pull request is held: it is a draft, conflicts with its base, has
   changes requested at its head or carries a hold label. The diff reads the
   API as it builds on the platform it runs on, so a name that exists only on
   another operating system or architecture is not compared.
2. **Golden sealed blobs.** Sealed values produced by earlier releases are
   kept in the repository, and the current code must open each one to the
   expected plaintext. The releases held are those listed in
   [RECORD.md](../../testdata/golden-blobs/RECORD.md), today `v0.12.0-alpha`
   and `v0.13.0-alpha`.
3. **Consumer check.** A release tag is fetched as a consumer would fetch
   it and built at that tag: the root through a throwaway consumer, which is
   also run, and a backend module by building every one of its packages. It
   runs on every root tag and every backend module tag, and a failure fails
   that release. The check runs after the tag is pushed: a failed root tag
   gets no GitHub release, but the tag itself stays and `go get` can still
   fetch it.
4. **Deprecation check.** Every exported identifier of a published package
   whose doc comment has a paragraph that starts with `Deprecated:` must be
   named by an entry under a `### Deprecated` heading in `changelog.d/` or
   `CHANGELOG.md`, a method or a field together with its type, as in
   `Type.Method`. The check does not measure how long a deprecation lasts, and
   it does not check the deprecation of a whole package.

The [architecture](architecture.md) says how the freeze is switched on; the
[engineering](engineering.md) page says how to run the first three guards.
`make check-buildgates` runs the fourth.

## Pin and check a release

Pin a release by its tag:

```sh
go get github.com/jeremyhahn/go-enclave@<tag>                  # for example @v0.12.0-alpha
go get github.com/jeremyhahn/go-enclave/backends/amdsev@<version>
```

A backend module's version is the part of its tag after the module path:
`backends/tpm/v0.13.0-alpha` is `@v0.13.0-alpha`. Go 1.27.5 or later.

Contributors run the guards by hand from a clone:

| Command | Runs |
|---|---|
| `make check-public-surface` | The exported-API diff, printing every change it finds; it needs the module proxy |
| `make test-public-surface-stability` | The root package's unit tests, which include the golden sealed blobs |
| `make consumer-check TAG=<tag>` | The consumer check of the root release `<tag>`; for a backend module add `MODULE=backends/<m>` and give its version alone, as in `TAG=v0.13.0-alpha` |

On a good release `make consumer-check` ends with
`consumer-check: github.com/jeremyhahn/go-enclave@<tag> builds and runs in a fresh consumer`.
With `MODULE=backends/<m>` it ends with
`consumer-check: github.com/jeremyhahn/go-enclave/backends/<m>@<version> builds every package against github.com/jeremyhahn/go-enclave@<root version> in a fresh consumer`.
