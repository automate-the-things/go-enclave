### Added

- **memory-enclave**: Fuzz targets for the residue scanner: `FuzzParseMapsHeader` checks the maps-line parser against an independent reading of the header, and `FuzzFind` walks synthetic maps text over an image at a fixed base, failing on any read outside a swept range and on any hit that differs from the needle's true placement (#366).

### Fixed

- **memory-enclave**: `memscan.ParseMapsHeader` no longer accepts a header whose low bound is above its high bound (#366).
- **memory-enclave**: A refused munmap in release's fallback after a denied mprotect is now a `*LockedMemoryError` in the `CleanupError` (matching `ErrLockedMemoryUnavailable`), like every other refused release.
- **memory-enclave**: `NewMemory` now refuses a read-only source, such as a frozen enclave's view inside its `WithBytes`, with `ErrSourceReadOnly` and leaves it as it was, instead of crashing the process on the wipe.
