# Golden sealed blobs

> **Status: REFERENCE** · Scope: go-enclave · Last verified: 2026-12-27

Each directory holds the blob contract v1 vectors that one release of the
root module shipped, copied from its module zip by
`scripts/golden-blobs.sh`. The copy is unchanged except that the script
removes every `derived_key` line: the test derives that HKDF output from
`root_key` when it runs, so no file stores it. The key material in them is a fixed test pattern,
never a real key. `golden_blobs_test.go` opens every one with the current
code; see [docs/public-surface-stability/engineering.md](../../docs/public-surface-stability/engineering.md#golden-sealed-blobs).

Releases before `v0.12.0-alpha` shipped no vectors, so none is here.

| Directory | Produced by | Command |
|---|---|---|
| `v0.12.0-alpha` | `github.com/jeremyhahn/go-enclave@v0.12.0-alpha`, its testdata/contract-v1 vectors | `make golden-blobs TAG=v0.12.0-alpha` |
| `v0.13.0-alpha` | `github.com/jeremyhahn/go-enclave@v0.13.0-alpha`, its testdata/contract-v1 vectors | `make golden-blobs TAG=v0.13.0-alpha` |
