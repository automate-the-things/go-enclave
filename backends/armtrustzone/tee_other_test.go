//go:build !linux

package armtrustzone

import (
	"errors"
	"runtime"
	"testing"
)

func TestConnectRefusesOffLinux(t *testing.T) {
	b, err := Connect("/dev/tee0")
	var pe *PlatformError
	if b != nil || !errors.Is(err, ErrUnsupportedPlatform) || !errors.As(err, &pe) || pe.GOOS != runtime.GOOS {
		t.Fatalf("Connect = %v, %v; want a PlatformError for %s", b, err, runtime.GOOS)
	}
}

func TestVaultClient_RefusesOffLinux(t *testing.T) {
	var c client
	ctx := t.Context()
	if _, err := c.vaultStore(ctx, []byte{1}); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("vaultStore = %v; want ErrUnsupportedPlatform", err)
	}
	if err := c.vaultFetch(ctx, itemName{}, make([]byte, 1)); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("vaultFetch = %v; want ErrUnsupportedPlatform", err)
	}
	if err := c.vaultWipe(ctx, itemName{}); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("vaultWipe = %v; want ErrUnsupportedPlatform", err)
	}
	if err := c.vaultTryWipe(itemName{}); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("vaultTryWipe = %v; want ErrUnsupportedPlatform", err)
	}
	if v, err := openVaultClient("/dev/tee0", 0); v != nil || !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("openVaultClient = %v, %v; want ErrUnsupportedPlatform", v, err)
	}
}
