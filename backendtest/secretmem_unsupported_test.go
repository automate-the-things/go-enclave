//go:build !linux || !(386 || amd64 || arm64 || loong64 || riscv64 || s390x)

package backendtest

import (
	"errors"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
)

// Off Linux, and on Linux architectures without memfd_secret support in the
// package, NewSecretMemory refuses with ErrMemfdSecretUnavailable by design.
func TestBackendConformance_SecretMemory(t *testing.T) {
	a, err := enclave.NewAllocator(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	b, err := enclave.NewSecretMemory(a)
	if b != nil || !errors.Is(err, enclave.ErrMemfdSecretUnavailable) {
		t.Fatalf("NewSecretMemory = %v, %v on this platform; want nil and ErrMemfdSecretUnavailable", b, err)
	}
}
