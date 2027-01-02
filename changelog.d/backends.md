### Added

- **backends**: arm-trustzone keeps imported items in the vault trusted application's secure-world RAM: `*VaultBackend` is an `enclave.Importer`, `*Backend` (and so `*VaultBackend`) is an `enclave.Sweeper`, `Sweep` waits for no call in flight, and `Close` wipes the live items and returns the error of a wipe that fails. Every process in the vault group can list and fetch the group's items, and `Import` refuses a read-only source with `enclave.ErrSourceReadOnly` and leaves it as it was.
- **backends**: arm-trustzone `Connect` takes options, and `WithVaultGroup(gid)` (or `Connector.Options`) opens the vault session with GROUP login on a dedicated group after checking in `/etc/group` and `/etc/passwd` that no account but the process's own is a member, refusing with `*VaultGroupError` (`ErrVaultGroupRefused`) otherwise, or when the group is missing or either file cannot be read. Only the `*VaultBackend` that `Backend.Vault` and, with the option, `Connector.Connect` return has `Import`; without the option `Vault` returns `ErrVaultGroupUnset` and the `*Backend` claims no import.
- **backends**: arm-trustzone vault errors: a full store is `ErrVaultFull` (`*VaultFullError`), an item above 4096 bytes imported with `PurposeMaterial` is `ErrVaultItemSize` (`*VaultItemSizeError`), an empty one `enclave.ErrEmptyEnclave`, and reading an item the vault does not hold `ErrVaultItemUnknown` (`*VaultItemUnknownError`).

### Changed

- **BREAKING** backends: arm-trustzone `Connect` has a new function type, `func(string, ...Option) (*Backend, error)`: a call compiles unchanged, but a variable or parameter of the old type needs the new type or a function literal around the call. See [Upgrading](docs/README.md#upgrading).

### Fixed

- **backends**: the SEV-SNP and TDX backends' `Import` now refuses a read-only source with `ErrSourceReadOnly` and leaves it as it was, instead of crashing the process.
- **backends**: the text of arm-trustzone's `ErrShortRandom` now says that the trusted application did not return the number of random bytes asked for, which is true when it reports more bytes as well as fewer. ([#551](https://github.com/jeremyhahn/go-enclave/issues/551))
