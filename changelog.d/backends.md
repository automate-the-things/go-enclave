### Added

- **backends**: arm-trustzone keeps imported items in the vault trusted application's secure-world RAM: `*Backend` is an `enclave.Importer` and `enclave.Sweeper`, `Sweep` never waits and `Close` wipes the live items. Every process in the vault group can list and fetch the group's items.
- **backends**: arm-trustzone `Connect` takes options, and `WithVaultGroup(gid)` (or `Connector.Options`) opens the vault session with GROUP login on a dedicated group after checking that its only member is the process's own account, refusing with `*VaultGroupError` (`ErrVaultGroupRefused`) otherwise or when the group or account database cannot be read. Without it no vault session opens and `Import` returns `ErrVaultGroupUnset`.
- **backends**: arm-trustzone vault errors: a full store is `ErrVaultFull` (`*VaultFullError`), an item outside 1 to 4096 bytes `ErrVaultItemSize` (`*VaultItemSizeError`) and an item the vault does not hold `ErrVaultItemUnknown` (`*VaultItemUnknownError`).
