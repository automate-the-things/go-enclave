# shellcheck shell=sh disable=SC2034
# tool-pins.sh: the analysis tools' pins and the fixture and builder image pins, read by the Makefile, the scripts and the devcontainer build; NAME=value lines only, comments on their own lines.
GOLANGCI_VERSION=v2.15.0
# Raise with `go list -m github.com/securego/gosec/v2@latest`.
GOSEC_VERSION=v2.30.0
# gosec is built against this x/tools: the latest release, never older than the
# v0.52.0 gosec's go.mod names. An old x/tools such as v0.49.0 cannot read the
# export data (version 5) Go 1.27 writes, so every import fails to type-check.
XTOOLS_VERSION=v0.53.0
# golang.org/x/net for the same gosec build module: gosec's own requirement is
# older than the release the toolchain image's trivy scan accepts. Raise with
# `go list -m golang.org/x/net@latest`. It must be at least the x/net version
# the go.mod of x/tools at XTOOLS_VERSION requires (v0.63.0 for x/tools
# v0.53.0), or the gosec build fails to resolve.
XNET_VERSION=v0.63.0
# Raise with `go list -m golang.org/x/vuln@latest`.
GOVULNCHECK_VERSION=v1.10.0
# Raise with `go list -m github.com/CycloneDX/cyclonedx-gomod@latest`.
CYCLONEDX_GOMOD_VERSION=v1.12.0
# Raise with `go list -m github.com/rhysd/actionlint@latest`.
ACTIONLINT_VERSION=v1.7.12
#
# trivy and shellcheck are release archives pinned by four SHA-256s each: the
# archive per Linux arch and the binary inside it (see scripts/tool.sh).
# Raise a version and all four of its hashes together, or not at all.
#
# trivy's archive hashes are from the release's trivy_0.77.0_checksums.txt.
TRIVY_VERSION=v0.77.0
TRIVY_SHA256_LINUX_AMD64=c9504e6ff8184b91e8e7266c84ad8538f76347f1e5488e07cb083855883cd9a6
TRIVY_SHA256_LINUX_ARM64=fd74c0251b136a68532f1cdbe38c3a52c2da1b4f11b0b81f643babfbc36ca595
TRIVY_BIN_SHA256_LINUX_AMD64=ced1c210b96d6c27142c6d08b2abcd5a818cc3248c9d98deb23e8f93ed39ac37
TRIVY_BIN_SHA256_LINUX_ARM64=e6534bc9ee81c177b0c780eb555fa738e76f5d3206a359ae3493f2c1b3721c2c
# The shellcheck pin (actionlint and lint-scripts). Upstream publishes no
# checksums; these are the SHA-256s of the v0.11.0 release archives and of the
# binaries inside them, computed from the downloads.
SHELLCHECK_VERSION=v0.11.0
SHELLCHECK_SHA256_LINUX_AMD64=8c3be12b05d5c177a04c29e3c78ce89ac86f1595681cab149b65b97c4e227198
SHELLCHECK_SHA256_LINUX_ARM64=12b331c1d2db6b9eb13cfca64306b1b157a86eb69db83023e261eaa7e7c14588
SHELLCHECK_BIN_SHA256_LINUX_AMD64=4da528ddb3a4d1b7b24a59d4e16eb2f5fd960f4bd9a3708a15baddbdf1d5a55b
SHELLCHECK_BIN_SHA256_LINUX_ARM64=127f13925eadd52c341bca0ebaf9ab0dbd78c6468f30a8f262a528bf8de47546
# The OP-TEE fixture's trusted-firmware tag and the commit it peels to; raise both together.
TRUSTED_FIRMWARE_TAG=v0.4.2-alpha
TRUSTED_FIRMWARE_COMMIT=e0ae83d062b45dccc0e4cf08c87bf6def80a946c
# The OP-TEE QEMU fixture image, pinned by manifest digest; see docs/backend-conformance/engineering.md#fixture-image-contract.
OPTEE_FIXTURE_IMAGE=ghcr.io/jeremyhahn/go-enclave-optee-fixture@sha256:107175c7463eddbe14bd9feca741e9ba6b29a18d5412cd04e92bdbf7a7d6a012
# The BuildKit image of CI's docker-container builder (scripts/devcontainer.sh builder-create), pinned by its index digest.
BUILDKIT_IMAGE=moby/buildkit:v0.35.1@sha256:baf6138eb8c37644800c7c913fba051e840ebb9ba13eaf92d92ef9a1712d0b4c
