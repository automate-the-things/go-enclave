### Added

- **provider-conformance**: a provider whose `Unprotect` modifies the blob it is handed, after a successful call or a refused one, now fails `providertest.TestProvider`; the Sealer passes its stored blob with no copy, so such a provider breaks the next `Open` of that Sealed value.

### Fixed

- **provider-conformance**: `TestProvider` reports `ErrNotMeasured`, not a `PropertyError`, when the host has too little locked memory for its `UnsealRoot` checks.
