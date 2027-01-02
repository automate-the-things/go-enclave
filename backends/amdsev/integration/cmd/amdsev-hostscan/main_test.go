package main

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/jeremyhahn/go-enclave/backends/amdsev/integration/hostscan"
)

func TestAmdSev_RunRefusesBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no arguments", nil, "usage"},
		{"three arguments", []string{"1", "00", "00"}, "usage"},
		{"a pid that is not a number", []string{"qemu", "00"}, "not a process id"},
		{"a zero pid", []string{"0", "00"}, "not a process id"},
		{"a negative pid", []string{"-5", "00"}, "not a process id"},
		{"an odd needle", []string{"1", "abc"}, "hex"},
		{"an empty needle", []string{"1", ""}, "hex"},
		{"the scanner itself", []string{strconv.Itoa(os.Getpid()), "00"}, "scanner itself"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if rc := run(tc.args, &out, &errOut); rc != 2 || !strings.Contains(errOut.String(), tc.want) {
				t.Fatalf("rc %d, stderr %q; want 2 naming %q", rc, errOut.String(), tc.want)
			}
		})
	}
}

// TestAmdSev_RunFoundAndNotFound scans a child shell whose $0 is a marker string.
func TestAmdSev_RunFoundAndNotFound(t *testing.T) {
	marker := "amdsev-hostscan-test-marker-5e1f"
	cmd := exec.Command("sh", "-c", "echo ready; read -r x", marker)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	childOut, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	// Scan only once the shell is running its script: while the loader still
	// maps and unmaps files, a mapping can vanish under the scan, which the
	// scan rightly reports as incomplete. The marker is in the child's argv.
	if line, err := bufio.NewReader(childOut).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("child: %q, %v", line, err)
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	var out, errOut bytes.Buffer
	rc := run([]string{pid, hex.EncodeToString([]byte(marker))}, &out, &errOut)
	if rc != 1 || !strings.HasPrefix(out.String(), "found in pid "+pid) {
		t.Fatalf("marker: rc %d, stdout %q, stderr %q; want 1, found", rc, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	rc = run([]string{pid, "f00dfacecafe5e1f00dfacecafe5e1f0"}, &out, &errOut)
	if rc != 0 || !strings.Contains(out.String(), "not found in pid "+pid) {
		t.Fatalf("absent needle: rc %d, stdout %q, stderr %q; want 0, not found", rc, out.String(), errOut.String())
	}
}

// An incomplete scan that found the needle still reports it: an unreadable
// mapping proves nothing about the needle's absence, but a hit proves its
// presence. An incomplete scan that found nothing stays an error.
func TestAmdSev_RunIncompleteScan(t *testing.T) {
	const (
		hit     = "7f0000000000-7f0000001000 rw-p 00000000 00:00 0"
		skipped = "7f0000002000-7f0000003000 rw-s 00000000 00:05 1 /dev/mem: input/output error"
	)
	tests := []struct {
		name    string
		hits    []string
		wantRC  int
		wantOut string
	}{
		{name: "found", hits: []string{hit}, wantRC: 1, wantOut: "found in pid 4242: " + hit},
		{name: "not found", hits: nil, wantRC: 2, wantOut: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := scan
			t.Cleanup(func() { scan = orig })
			scan = func(int, []byte) (hostscan.Result, error) {
				return hostscan.Result{Hits: tt.hits, Read: 1, Skipped: []string{skipped}},
					&hostscan.IncompleteError{Read: 1, Skipped: []string{skipped}}
			}
			var out, errOut bytes.Buffer
			rc := run([]string{"4242", "00ff"}, &out, &errOut)
			if rc != tt.wantRC {
				t.Fatalf("rc %d, stdout %q, stderr %q; want %d", rc, out.String(), errOut.String(), tt.wantRC)
			}
			if tt.wantOut != "" && !strings.HasPrefix(out.String(), tt.wantOut) {
				t.Fatalf("stdout %q; want %q", out.String(), tt.wantOut)
			}
			if tt.wantOut == "" && out.Len() != 0 {
				t.Fatalf("stdout %q; want empty", out.String())
			}
			if !strings.Contains(errOut.String(), "skipped "+skipped) {
				t.Fatalf("stderr %q; want the skipped mapping", errOut.String())
			}
		})
	}
}
