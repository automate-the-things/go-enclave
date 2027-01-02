# Backend conformance — API

> **Status: NORMATIVE** · Scope: go-enclave · Last verified: 2026-12-27
> Conflicts with this document are defects. For shipped behavior the code is canonical: fix this document to match it.

## Transports

The embedded Go call is the only transport; the suite runs inside the backend
author's test binary. Other transports are not applicable (see
[memory-enclave/api.md](../memory-enclave/api.md#transports)).

| Capability | Embedded Go call | REST / gRPC / QUIC / MCP / Unix socket |
|---|---|---|
| Run the conformance suite | `backendtest.TestBackend(ctx, backendtest.Config{...}) error` | N/A |
| Describe the backend | `backendtest.Config{New, BackendCapabilities, Handles, SkipResidueSweep, VerifyEvidence, Logf}` | N/A |
| Describe a kind of handle | `backendtest.HandleCase{Name, New, Import, ImportSize, Capabilities}` | N/A |
| Tell a harness error from a run that did not finish, from a backend defect | `errors.Is(err, backendtest.ErrInvalidConfig)`, `errors.Is(err, backendtest.ErrAborted)`, `var fe *backendtest.FindingsError; errors.As(err, &fe)` | N/A |
| Tell what a finding is | `errors.Is(err, backendtest.ErrNotMeasured)`, `errors.Is(err, backendtest.ErrUncheckedCapability)`, `var pe *backendtest.PropertyError; errors.As(err, &pe)` | N/A |
| Check that a hardware module refuses on a host without its hardware | `backendtest.CheckRefusal(ctx, backendtest.RefusalConfig{New, Probe, Step}) error` | N/A |
| Tell what a refusal finding is | `var pe *backendtest.PropertyError; errors.As(err, &pe)`, then `pe.Property` against `backendtest.PropertyRefusalNew` … `PropertyRefusalBudget`; `errors.Is(err, backendtest.ErrBudgetNotMeasured)`, `errors.Is(err, backendtest.ErrAborted)` | N/A |
| Tell a harness that tested nothing | `errors.Is(err, backendtest.ErrNoEndpoint)`, `errors.Is(err, backendtest.ErrNoRegistration)` | N/A |

## Exported symbols

`TestBackend`, `Config`, `HandleCase`; `CheckRefusal`, `RefusalConfig` and
the properties it reports, `PropertyRefusalNew`, `PropertyRefusalProbe`,
`PropertyRefusalTyped`, `PropertyRefusalStep`, `PropertyRefusalRegistration`
and `PropertyRefusalBudget`; sentinels `ErrInvalidConfig`, `ErrAborted`,
`ErrNotMeasured`, `ErrUncheckedCapability`, `ErrNoEndpoint`,
`ErrNoRegistration`, `ErrBudgetNotMeasured`; error types `ConfigError`
(fields `Field`, `Reason`), `AbortedError` (`Cause`), `NotMeasuredError`
(`Property`, `Reason`), `UncheckedCapabilityError` (`Case`, `Capability`,
`Reason`), `EndpointError` (`Variable`), `RegistrationError` (`Backend`),
`BudgetNotMeasuredError` (`When`), `FindingsError` (`Findings`) and
`PropertyError` (`Property`, `Detail`). The last two have no sentinel: match
them with `errors.As`. Contracts and error mapping:
[engineering.md](engineering.md#exported-surface).

## Versioning

Pre-1.0: see [Upgrading](../README.md#upgrading) for every breaking change to
this capability.
