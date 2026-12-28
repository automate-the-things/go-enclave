package armtrustzone

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"testing"
	"time"
)

func TestConnectOnAMissingDevice(t *testing.T) {
	endpoint := filepath.Join(t.TempDir(), "tee0")
	b, err := Connect(endpoint)
	var de *DeviceError
	if b != nil || !errors.Is(err, ErrDeviceUnavailable) || !errors.As(err, &de) {
		t.Fatalf("Connect(%q) = %v, %v; want a DeviceError", endpoint, b, err)
	}
	if de.Endpoint != endpoint || de.Op != "open" || !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("DeviceError = %+v, want the endpoint, op open and a cause matching fs.ErrNotExist", de)
	}
	if _, err := (Connector{}).Connect(endpoint); !errors.Is(err, ErrDeviceUnavailable) {
		t.Errorf("Connector.Connect(%q) = %v, want ErrDeviceUnavailable", endpoint, err)
	}
}

// TestCanceledWaitForTheSessionLock checks that a caller queued behind
// another holder of the session lock leaves once its context is done.
func TestCanceledWaitForTheSessionLock(t *testing.T) {
	c := &client{sem: make(chan struct{}, 1)}
	c.sem <- struct{}{} // another operation holds the session

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := c.getInfo(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("getInfo(canceled) = %v, want context.Canceled", err)
	}
	if err := c.fillRandom(canceled, make([]byte, 1), nil); !errors.Is(err, context.Canceled) {
		t.Errorf("fillRandom(canceled) = %v, want context.Canceled", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, _, err := c.getInfo(ctx); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("getInfo(ctx) = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("getInfo still waits for the session lock after its context ended")
	}
	// Every other call that takes a caller's context leaves the queue too.
	for _, tc := range []struct {
		name string
		call func(context.Context) error
	}{
		{"fillRandom", func(ctx context.Context) error { return c.fillRandom(ctx, make([]byte, 1), nil) }},
		{"seal", func(ctx context.Context) error { _, err := c.seal(ctx, []byte{1}, nil); return err }},
		{"unseal", func(ctx context.Context) error { return c.unseal(ctx, []byte{1}, nil, make([]byte, 1)) }},
		{"vaultStore", func(ctx context.Context) error { _, err := c.vaultStore(ctx, []byte{1}); return err }},
		{"vaultFetch", func(ctx context.Context) error { return c.vaultFetch(ctx, itemName{}, make([]byte, 1)) }},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- tc.call(ctx) }()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("%s(ctx) = %v, want context.DeadlineExceeded", tc.name, err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s still waits for the session lock after its context ended", tc.name)
		}
	}
	if len(c.sem) != 1 {
		t.Error("a canceled caller released a lock it never took")
	}
}
