### Fixed

- **linux-secretmem**: The `NewSecretMemory` backend's `Import` now refuses a read-only source, such as a frozen enclave's view inside its `WithBytes`, with `ErrSourceReadOnly` and leaves it as it was, instead of crashing the process on the wipe.
