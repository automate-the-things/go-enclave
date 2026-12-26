# shellcheck shell=sh disable=SC2034
# tool-pins.sh: the analysis tools' pins and the fixture and builder image pins, read by the Makefile, the scripts and the devcontainer build; NAME=value lines only, comments on their own lines.
GOLANGCI_VERSION=v2.16.0
# Raise with `go list -m github.com/securego/gosec/v2@latest`.
GOSEC_VERSION=v2.31.0
# gosec is built against this x/tools: the latest release, never older than the
# v0.54.0 gosec's go.mod names. An old x/tools such as v0.49.0 cannot read the
# export data (version 5) Go 1.27 writes, so every import fails to type-check.
XTOOLS_VERSION=v0.54.0
# golang.org/x/net for the gosec, cyclonedx-gomod and trivy build modules (scripts/tool.sh):
# the toolchain image's trivy scan refuses an x/net with a fixed CRITICAL or
# HIGH finding in either binary, and both upstreams can lag the fix. Raise with
# `go list -m golang.org/x/net@latest`. It must be at least the x/net version
# the go.mod of x/tools at XTOOLS_VERSION requires (v0.65.0 for x/tools
# v0.54.0), or the gosec build fails to resolve.
XNET_VERSION=v0.65.0
# golang.org/x/crypto and golang.org/x/text for the cyclonedx-gomod build
# module, for the same reason: its release pins versions the scan refuses.
# Raise with `go list -m golang.org/x/crypto@latest golang.org/x/text@latest`.
XCRYPTO_VERSION=v0.62.0
XTEXT_VERSION=v0.45.0
# Raise with `go list -m golang.org/x/vuln@latest`.
GOVULNCHECK_VERSION=v1.11.0
# Raise with `go list -m github.com/CycloneDX/cyclonedx-gomod@latest`.
CYCLONEDX_GOMOD_VERSION=v1.12.0
# Raise with `go list -m github.com/rhysd/actionlint@latest`.
ACTIONLINT_VERSION=v1.7.12
#
# trivy is built from source at TRIVY_VERSION against XNET_VERSION with the
# module's Go toolchain (scripts/tool.sh build_trivy): its release binaries
# are built with an older Go and x/net than the toolchain image's scan
# accepts. go.sum and the checksum database verify the modules, so there is no
# archive hash; the build is reproducible (-trimpath, CGO_ENABLED=0), and the
# two hashes below are of that build per Linux arch, which tool.sh and
# build/ci/toolchain-trivy.sh require of any trivy they run. Raise them with
# TRIVY_VERSION, XNET_VERSION or the Go toolchain (go.mod), never on their own:
# a failed install prints the hash it built. These are of the go1.27.5 build.
TRIVY_VERSION=v0.77.0
TRIVY_BIN_SHA256_LINUX_AMD64=f28154e5e30fecdd518b0bc144f2c82f3bfcaab6b4bbec2852ff84b8061c3732
TRIVY_BIN_SHA256_LINUX_ARM64=40d8da115bf42b4e5bb336ccfe3bd38501d751926c496d8da82de32bbcdf056e
#
# The shellcheck binary is a release archive pinned by four SHA-256s: the archive per
# Linux arch and the binary inside it (see scripts/tool.sh). Raise its version
# and all four hashes together, or not at all.
#
# The shellcheck pin (actionlint and lint-scripts). The archive hashes are the
# SHA-256 digests GitHub lists for the v0.12.0 release assets, checked against
# the downloads; upstream publishes no checksum file, so the binary hashes are
# computed from the binaries inside those archives.
SHELLCHECK_VERSION=v0.12.0
SHELLCHECK_SHA256_LINUX_AMD64=28827970d4166f58329182a0593f506ea54b40e34f18414ff43392baff9dc754
SHELLCHECK_SHA256_LINUX_ARM64=ce1d8583a588c1065afc6808ee2d80746d463228323281e625300b3c5df35491
SHELLCHECK_BIN_SHA256_LINUX_AMD64=2e1c33d3178d2638978618a20bdb9d0dc099899d2570d91a6f5cc37224aece46
SHELLCHECK_BIN_SHA256_LINUX_ARM64=f918f8d475b2442ad93bf4f61c57fd31d115996321ec723cb8c2264a4e3c1327
# The OP-TEE fixture's trusted-firmware tag and the commit it peels to; raise both together.
TRUSTED_FIRMWARE_TAG=v0.4.2-alpha
TRUSTED_FIRMWARE_COMMIT=e0ae83d062b45dccc0e4cf08c87bf6def80a946c
# The OP-TEE QEMU fixture image, pinned by manifest digest; see docs/backend-conformance/engineering.md#fixture-image-contract.
OPTEE_FIXTURE_IMAGE=ghcr.io/jeremyhahn/go-enclave-optee-fixture@sha256:107175c7463eddbe14bd9feca741e9ba6b29a18d5412cd04e92bdbf7a7d6a012
# The BuildKit image of CI's docker-container builder (scripts/devcontainer.sh builder-create), pinned by its index digest.
BUILDKIT_IMAGE=moby/buildkit:v0.35.2@sha256:806a47f64ca083ba5729962932a9a5221cce2caf09948e20e671161835091f0c
