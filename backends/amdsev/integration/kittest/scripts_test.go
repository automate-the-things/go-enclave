// Package kittest drives the SEV-SNP kit's scripts (scripts/amd-sev-snp) on
// their paths that need no SNP host: argument checks, the host record on fake
// /proc, /sys and /dev trees, dry runs and pin checks. The hardware paths run
// under make integration-test-amd-sev.
package kittest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// scripts is scripts/amd-sev-snp of this checkout.
func scripts(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	d := filepath.Join(filepath.Dir(file), "..", "..", "..", "..", "scripts", "amd-sev-snp")
	if _, err := os.Stat(filepath.Join(d, "run.sh")); err != nil {
		t.Fatalf("scripts/amd-sev-snp: %v", err)
	}
	return d
}

type result struct {
	code           int
	stdout, stderr string
}

// sh runs script with args under env (added to a minimal environment).
func sh(t *testing.T, script string, env []string, args ...string) result {
	t.Helper()
	cmd := exec.Command("sh", append([]string{filepath.Join(scripts(t), script)}, args...)...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "LC_ALL=C"}, env...)
	cmd.Dir = t.TempDir()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%s: %v", script, err)
		}
		code = ee.ExitCode()
	}
	return result{code, out.String(), errOut.String()}
}

func (r result) want(t *testing.T, code int, needles ...string) {
	t.Helper()
	all := r.stdout + r.stderr
	for _, n := range needles {
		if !strings.Contains(all, n) {
			t.Errorf("output lacks %q", n)
		}
	}
	if r.code != code || t.Failed() {
		t.Fatalf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", r.code, code, r.stdout, r.stderr)
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// snpRoot is a fake root of an SNP-ready host.
func snpRoot(t *testing.T) (root, klog string) {
	t.Helper()
	root = t.TempDir()
	write(t, filepath.Join(root, "proc", "cpuinfo"), "processor\t: 0\nvendor_id\t: AuthenticAMD\ncpu family\t: 25\nmodel\t\t: 17\nmodel name\t: AMD EPYC 9124 16-Core Processor\nstepping\t: 1\nflags\t\t: fpu sme sev sev_es sev_snp\n\n")
	for _, p := range []string{"sev", "sev_es", "sev_snp"} {
		write(t, filepath.Join(root, "sys", "module", "kvm_amd", "parameters", p), "Y\n")
	}
	write(t, filepath.Join(root, "dev", "kvm"), "")
	write(t, filepath.Join(root, "dev", "sev"), "")
	klog = filepath.Join(t.TempDir(), "klog")
	write(t, klog, "[    5.1] ccp 0000:01:00.5: sev enabled\n[    5.2] ccp 0000:01:00.5: SEV-SNP API:1.55 build:21\n")
	return root, klog
}

// sevRoot is a host with SEV and SEV-ES but no SEV-SNP: the CPU flag and the
// kvm_amd parameter for SNP are absent or off, as where the firmware has no
// SNP setting.
func sevRoot(t *testing.T) (root, klog string) {
	t.Helper()
	root = t.TempDir()
	write(t, filepath.Join(root, "proc", "cpuinfo"), "processor\t: 0\nvendor_id\t: AuthenticAMD\ncpu family\t: 23\nmodel\t\t: 49\nmodel name\t: AMD EPYC 7302 16-Core Processor\nstepping\t: 0\nflags\t\t: fpu sme sev sev_es\n\n")
	write(t, filepath.Join(root, "sys", "module", "kvm_amd", "parameters", "sev"), "Y\n")
	write(t, filepath.Join(root, "sys", "module", "kvm_amd", "parameters", "sev_es"), "Y\n")
	write(t, filepath.Join(root, "sys", "module", "kvm_amd", "parameters", "sev_snp"), "N\n")
	write(t, filepath.Join(root, "dev", "kvm"), "")
	write(t, filepath.Join(root, "dev", "sev"), "")
	klog = filepath.Join(t.TempDir(), "klog")
	write(t, klog, "[    5.1] ccp 0000:01:00.5: sev enabled\n[    5.2] ccp 0000:01:00.5: SEV API:0.24 build:18\n")
	return root, klog
}

func TestAmdSev_HostRecordReadyHost(t *testing.T) {
	root, klog := snpRoot(t)
	sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog}).
		want(t, 0, "AuthenticAMD", "AMD EPYC 9124", "cpu stepping: 1\n", "1.55", "guests: sev sev-es", "amd-sev: ready")
	sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog, "AMDSEV_GUESTS=sev sev-es snp"}).
		want(t, 0, "guests: sev sev-es snp", "amd-sev: ready")
}

// A host whose firmware offers SEV and SEV-ES but not SNP runs the default
// guests, and refuses an SNP guest naming what SNP lacks.
func TestAmdSev_HostRecordSEVOnlyHost(t *testing.T) {
	root, klog := sevRoot(t)
	sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog}).
		want(t, 0, "AMD EPYC 7302", "amd-sev: ready")
	r := sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog, "AMDSEV_GUESTS=snp"})
	r.want(t, 2, "cannot run", "sev_snp", "kvm_amd sev_snp=Y")
	if strings.Contains(r.stderr, "sev_es CPU flag") {
		t.Errorf("an SNP-only request named SEV-ES as missing: %s", r.stderr)
	}
}

func TestAmdSev_HostRecordRefusesAnUnknownGuest(t *testing.T) {
	root, klog := snpRoot(t)
	for _, g := range []string{"tdx", "plain", "sev snp-x", " "} {
		sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog, "AMDSEV_GUESTS=" + g}).
			want(t, 2, "AMDSEV_GUESTS")
	}
}

func TestAmdSev_HostRecordNamesWhatIsMissing(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "proc", "cpuinfo"), "processor\t: 0\nvendor_id\t: GenuineIntel\nflags\t\t: fpu vmx\n\n")
	klog := filepath.Join(t.TempDir(), "klog")
	write(t, klog, "")
	sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog}).
		want(t, 2, "cannot run", "the sev CPU flag", "the sev_es CPU flag", "/dev/kvm", "kvm_amd sev=Y", "kvm_amd sev_es=Y", "/dev/sev")
}

func TestAmdSev_HostRecordRefusesArguments(t *testing.T) {
	sh(t, "host-record.sh", nil, "extra").want(t, 2)
}

func TestAmdSev_GuestImageDryRun(t *testing.T) {
	cache := t.TempDir()
	sh(t, "guest-image.sh", []string{"AMDSEV_CACHE=" + cache}, "--dry-run", "all").
		want(t, 0, filepath.Join(cache, "kit"), "ovmf", "kernel", "qemu")
}

func TestAmdSev_GuestImageRefusesAnUnknownStep(t *testing.T) {
	sh(t, "guest-image.sh", []string{"AMDSEV_CACHE=" + t.TempDir()}, "bogus").want(t, 2, "bogus")
}

// TestAmdSev_GuestImageRefusesAMismatchedInput serves a file of the wrong
// content where the pinned OVMF package should be.
func TestAmdSev_GuestImageRefusesAMismatchedInput(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Fatalf("curl: %v (the kit fetches with it)", err)
	}
	snap := t.TempDir()
	for _, p := range []string{"e/edk2", "l/linux"} {
		if err := os.MkdirAll(filepath.Join(snap, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Every pinned .deb path gets the same wrong bytes; the first fetch fails.
	bogus := []byte("not the pinned package\n")
	sum := sha256.Sum256(bogus)
	r := sh(t, "guest-image.sh", []string{"AMDSEV_CACHE=" + t.TempDir(), "AMDSEV_SNAPSHOT=file://" + snap}, "--dry-run", "inputs")
	r.want(t, 0)
	for _, line := range strings.Split(r.stdout, "\n") {
		f := strings.Fields(line)
		for _, w := range f {
			if strings.HasSuffix(w, ".deb") && strings.HasPrefix(w, "file://") {
				write(t, strings.TrimPrefix(w, "file://"), string(bogus))
			}
		}
	}
	// The kit checks for dpkg-deb before it fetches. A stand-in on PATH lets
	// the test run where the host has none, and fails if extraction is reached
	// past the refused digest.
	tools := t.TempDir()
	write(t, filepath.Join(tools, "dpkg-deb"), "#!/bin/sh\necho \"dpkg-deb reached past a refused digest: $*\" >&2\nexit 3\n")
	if err := os.Chmod(filepath.Join(tools, "dpkg-deb"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := "PATH=" + tools + string(os.PathListSeparator) + os.Getenv("PATH")
	r = sh(t, "guest-image.sh", []string{"AMDSEV_CACHE=" + t.TempDir(), "AMDSEV_SNAPSHOT=file://" + snap, path}, "inputs")
	r.want(t, 2, hex.EncodeToString(sum[:]), "refusing it")
	if strings.Contains(r.stderr, "dpkg-deb reached") {
		t.Errorf("the kit extracted a package after refusing its digest:\n%s", r.stderr)
	}
}

// TestAmdSev_TaggedSuiteVets vets the hardware suite, whose amdsev tag keeps it
// out of every other vet. TestAmdSev_GuestImageInitrdModes already compiles the
// suite off hardware; this adds the vet, not the first compile. The settings
// are the ones guest-image.sh builds the suite with.
func TestAmdSev_TaggedSuiteVets(t *testing.T) {
	cmd := exec.Command("go", "vet", "-tags", "amdsev", ".")
	cmd.Dir = filepath.Join(scripts(t), "..", "..", "backends", "amdsev", "integration")
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOWORK=off", "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go vet -tags amdsev: %v\n%s", err, out)
	}
}

// TestAmdSev_GuestImageInitrdModes packs the initrd under umask 077 and
// requires every entry's mode and owner to be the script's, not the
// builder's: the guest's non-root child must traverse / and run
// /amdsev.test whatever umask and uid built the kit.
func TestAmdSev_GuestImageInitrdModes(t *testing.T) {
	cache := t.TempDir()
	write(t, filepath.Join(cache, "kit", "modules", "sev-guest.ko"), "module")
	if err := os.Chmod(filepath.Join(cache, "kit", "modules", "sev-guest.ko"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", "-c", `umask 077 && exec sh "$0" initrd`, filepath.Join(scripts(t), "guest-image.sh"))
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "LC_ALL=C", "AMDSEV_CACHE=" + cache, "GOPROXY=off"}
	for _, name := range []string{"GOMODCACHE", "GOCACHE", "GOFLAGS", "GOTOOLCHAIN"} {
		out, err := exec.Command("go", "env", name).Output()
		if err != nil {
			t.Fatalf("go env %s: %v", name, err)
		}
		cmd.Env = append(cmd.Env, name+"="+strings.TrimSpace(string(out)))
	}
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("guest-image.sh initrd: %v\n%s", err, out)
	}
	img, err := os.ReadFile(filepath.Join(cache, "kit", "initrd.img"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]uint64{
		".":                    0o040755,
		"amdsev.test":          0o100755,
		"dev":                  0o040755,
		"init":                 0o100755,
		"modules":              0o040755,
		"modules/sev-guest.ko": 0o100644,
		"proc":                 0o040755,
		"sys":                  0o040755,
		"tmp":                  0o041777,
	}
	got := newcEntries(t, img)
	for name, mode := range want {
		e, ok := got[name]
		if !ok {
			t.Errorf("initrd: no %s", name)
			continue
		}
		if e.mode != mode {
			t.Errorf("initrd: %s mode %o, want %o", name, e.mode, mode)
		}
		if e.uid != 0 || e.gid != 0 {
			t.Errorf("initrd: %s owner %d:%d, want 0:0", name, e.uid, e.gid)
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("initrd: unexpected entry %s", name)
		}
	}
}

type newcEntry struct{ mode, uid, gid uint64 }

// newcEntries parses a cpio newc archive into its entries by name, with
// any leading "./" removed.
func newcEntries(t *testing.T, b []byte) map[string]newcEntry {
	t.Helper()
	field := func(h []byte, i int) uint64 {
		v, err := strconv.ParseUint(string(h[6+8*i:14+8*i]), 16, 32)
		if err != nil {
			t.Fatalf("initrd: bad newc header field %d: %v", i, err)
		}
		return v
	}
	pad := func(n int) int { return (n + 3) &^ 3 }
	entries := map[string]newcEntry{}
	for off := 0; ; {
		if len(b)-off < 110 || string(b[off:off+6]) != "070701" {
			t.Fatalf("initrd: no newc header at offset %d", off)
		}
		h := b[off : off+110]
		size, namesize := int(field(h, 6)), int(field(h, 11))
		if namesize < 1 || off+110+namesize > len(b) {
			t.Fatalf("initrd: bad name size at offset %d", off)
		}
		name := string(b[off+110 : off+110+namesize-1])
		if name == "TRAILER!!!" {
			return entries
		}
		if name != "." {
			name = strings.TrimPrefix(name, "./")
		}
		entries[name] = newcEntry{field(h, 1), field(h, 2), field(h, 3)}
		off = pad(pad(off+110+namesize) + size)
		if off > len(b) {
			t.Fatalf("initrd: %s runs past the archive", name)
		}
	}
}

// kit is a fake kit directory with the files guest.sh wants.
func kit(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	for _, f := range []string{"OVMF.amdsev.fd", "vmlinuz", "initrd.img", "qemu-system-x86_64"} {
		write(t, filepath.Join(d, f), "")
	}
	return d
}

func TestAmdSev_GuestDryRunSNP(t *testing.T) {
	r := sh(t, "guest.sh", nil, "--kit", kit(t), "--pidfile", "/run/q.pid", "--dry-run", "snp")
	r.want(t, 0, "-accel kvm", "-pidfile /run/q.pid", "sev-snp-guest", "policy=0x30000", "confidential-guest-support=sev0", "memory-backend-memfd", "amdsev.mode=snp")
}

// SEV and SEV-ES guests boot with the sev-guest object: policy 0x1 forbids
// debugging, and SEV-ES adds bit 2 for the encrypted register state. Neither
// takes the SNP memfd backend.
func TestAmdSev_GuestDryRunSEV(t *testing.T) {
	for mode, policy := range map[string]string{"sev": "policy=0x1", "sev-es": "policy=0x5"} {
		r := sh(t, "guest.sh", nil, "--kit", kit(t), "--pidfile", "/run/q.pid", "--dry-run", mode)
		r.want(t, 0, "-accel kvm", "-pidfile /run/q.pid", "sev-guest,id=sev0", policy, "confidential-guest-support=sev0", "amdsev.mode="+mode)
		for _, absent := range []string{"sev-snp-guest", "memory-backend-memfd"} {
			if strings.Contains(r.stdout, absent) {
				t.Errorf("%s: the dry run names %q:\n%s", mode, absent, r.stdout)
			}
		}
	}
}

func TestAmdSev_GuestDryRunPlain(t *testing.T) {
	r := sh(t, "guest.sh", nil, "--kit", kit(t), "--dry-run", "plain")
	r.want(t, 0, "amdsev.mode=plain", "-accel kvm")
	if strings.Contains(r.stdout, "sev-snp-guest") || strings.Contains(r.stdout, "confidential-guest-support") {
		t.Fatalf("the plain control names SEV:\n%s", r.stdout)
	}
}

func TestAmdSev_GuestRefusals(t *testing.T) {
	k := kit(t)
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"no mode", []string{"--kit", k}, "usage"},
		{"an unknown mode", []string{"--kit", k, "tdx"}, "tdx"},
		{"a flag without its value", []string{"--kit", k, "snp", "--smp"}, "--smp"},
		{"a count that is not a number", []string{"--kit", k, "--smp", "two", "--dry-run", "snp"}, "two"},
		{"a missing kit file", []string{"--kit", t.TempDir(), "--dry-run", "snp"}, "guest-image.sh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sh(t, "guest.sh", nil, tc.args...).want(t, 2, tc.want)
		})
	}
}

// hostScanScripts are the kit's two entry points to the host scan:
// host-scan.sh, which the suite runs, and amdsev-host-scan.sh, the earlier
// kit's name for it. Both run the same scanner.
var hostScanScripts = []string{"host-scan.sh", "amdsev-host-scan.sh"}

func TestAmdSev_HostScanRefusesBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"none", nil},
		{"a pid that is not a number", []string{"qemu", "00"}},
		{"a needle that is not hex", []string{"1", "zz"}},
		{"an odd needle", []string{"1", "abc"}},
	} {
		for _, script := range hostScanScripts {
			t.Run(script+"/"+tc.name, func(t *testing.T) {
				sh(t, script, []string{"AMDSEV_HOSTSCAN=/bin/false"}, tc.args...).want(t, 2)
			})
		}
	}
}

// TestAmdSev_HostScanPassesTheHelpersStatus runs host-scan.sh on this test's
// own process with a fake helper that exits with a chosen status.
func TestAmdSev_HostScanPassesTheHelpersStatus(t *testing.T) {
	for _, script := range hostScanScripts {
		for _, code := range []int{0, 1, 2} {
			helper := filepath.Join(t.TempDir(), "scan")
			if err := os.WriteFile(helper, []byte("#!/bin/sh\necho \"helper $*\"\nexit "+strconv.Itoa(code)+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
			pid := os.Getpid()
			r := sh(t, script, []string{"AMDSEV_HOSTSCAN=" + helper}, itoa(pid), "00ff")
			r.want(t, code, "helper "+itoa(pid)+" 00ff")
		}
	}
}

// TestAmdSev_HostScanScriptsBuildTheModuleScanner reads both host-scan
// scripts: without AMDSEV_HOSTSCAN each builds the one scanner,
// backends/amdsev/integration/cmd/amdsev-hostscan, offline. The
// scanner's own tests cover what it builds; this checks where it comes from.
func TestAmdSev_HostScanScriptsBuildTheModuleScanner(t *testing.T) {
	for _, script := range hostScanScripts {
		b, err := os.ReadFile(filepath.Join(scripts(t), script))
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, want := range []string{"backends/amdsev/integration", "GOPROXY=off", "go build -o \"$helper\" ./cmd/amdsev-hostscan"} {
			if !strings.Contains(src, want) {
				t.Errorf("%s must build the module's scanner offline: no %q", script, want)
			}
		}
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestAmdSev_RunRefusesArguments(t *testing.T) {
	sh(t, "run.sh", nil, "extra").want(t, 2)
}

// TestAmdSev_RunStopsAtTheHostRecord is what make integration-test-amd-sev
// does on a host without SNP: step 1 fails and names what is missing.
func TestAmdSev_RunStopsAtTheHostRecord(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "proc", "cpuinfo"), "processor\t: 0\nvendor_id\t: AuthenticAMD\nflags\t\t: fpu sev\n\n")
	klog := filepath.Join(t.TempDir(), "klog")
	write(t, klog, "")
	cache := t.TempDir()
	sh(t, "run.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog, "AMDSEV_CACHE=" + cache}).
		want(t, 2, "step 1", "cannot run", "the sev_es CPU flag", "/dev/sev")
	sh(t, "run.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog, "AMDSEV_CACHE=" + cache, "AMDSEV_GUESTS=tdx"}).
		want(t, 2, "AMDSEV_GUESTS")
}

// Step 4 runs under sudo when the caller is not root, and sudo's secure_path
// need not hold go: run.sh must build amdsev-hostscan before that step and
// hand host-scan.sh its absolute path in AMDSEV_HOSTSCAN, so nothing under
// sudo builds. Reaching step 4 needs the hardware, so this reads the script.
func TestAmdSev_RunBuildsTheScannerBeforeSudo(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(scripts(t), "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	src := string(b)
	build := strings.Index(src, "go build -o \"$scanner\" ./cmd/amdsev-hostscan")
	sudo := strings.Index(src, "sudo -n --")
	if build < 0 || sudo < 0 || build > sudo {
		t.Fatalf("run.sh must build ./cmd/amdsev-hostscan into $scanner before its sudo step (build at %d, sudo at %d)", build, sudo)
	}
	if !strings.Contains(src, "scanner=$cache/amdsev-hostscan") {
		t.Error("run.sh must build the scanner to an absolute path under the cache")
	}
	pass := strings.Index(src, "AMDSEV_HOSTSCAN=\"$scanner\"")
	if pass < 0 || pass > sudo {
		t.Error("run.sh must pass the scanner to the step-4 environment as AMDSEV_HOSTSCAN=\"$scanner\"")
	}
}
