### Added

- **backends**: arm-trustzone keeps imported items in the vault trusted application's secure-world RAM: `*VaultBackend` is an `enclave.Importer`, `*Backend` (and so `*VaultBackend`) is an `enclave.Sweeper`, `Sweep` waits for no lock and `Close` wipes the live items. Every process in the vault group can list and fetch the group's items, and `Import` refuses a read-only source with `enclave.ErrSourceReadOnly` and leaves it as it was.
- **backends**: arm-trustzone `Connect` takes options, and `WithVaultGroup(gid)` (or `Connector.Options`) opens the vault session with GROUP login on a dedicated group after checking that its only member is the process's own account, refusing with `*VaultGroupError` (`ErrVaultGroupRefused`) otherwise or when the group or account database cannot be read. Only the `*VaultBackend` that `Backend.Vault` and, with the option, `Connector.Connect` return has `Import`; without the option `Vault` returns `ErrVaultGroupUnset` and the `*Backend` claims no import.
- **backends**: arm-trustzone vault errors: a full store is `ErrVaultFull` (`*VaultFullError`), an item above 4096 bytes `ErrVaultItemSize` (`*VaultItemSizeError`), an empty one `enclave.ErrEmptyEnclave` and an item the vault does not hold `ErrVaultItemUnknown` (`*VaultItemUnknownError`).

### Fixed

- **backends**: the SEV-SNP and TDX backends' `Import` now refuses a read-only source with `ErrSourceReadOnly` and leaves it as it was, instead of crashing the process.
- **backends**: the text of arm-trustzone's `ErrShortRandom` now says that the trusted application did not return the number of random bytes asked for, which is true when it reports more bytes as well as fewer. ([#551](https://github.com/jeremyhahn/go-enclave/issues/551))
