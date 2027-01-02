// Package kittest drives the AMD SEV kit's scripts (scripts/amd-sev-snp) on
// their paths that need no SEV host: argument checks, the host record on fake
// /proc, /sys and /dev trees, dry runs, pin checks, the initrd build, runs with
// stand-in tools, and the provider guest job's scripts. The hardware paths run
// under make integration-test-amd-sev.
package kittest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"maps"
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
	return shIn(t, t.TempDir(), filepath.Join(scripts(t), script), env, args...)
}

// shIn is sh for the script at path, run from dir.
func shIn(t *testing.T, dir, path string, env []string, args ...string) result {
	t.Helper()
	script := filepath.Base(path)
	cmd := exec.Command("sh", append([]string{path}, args...)...)
	cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "LC_ALL=C"}, env...)
	cmd.Dir = dir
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

// checkout is a fake checkout holding script and the lib.sh it sources, for a
// path that needs stand-ins for the scripts beside it. It returns the root
// and the script's directory.
func checkout(t *testing.T, script string) (root, dir string) {
	t.Helper()
	root = t.TempDir()
	dir = filepath.Join(root, "scripts", "amd-sev-snp")
	for from, to := range map[string]string{
		filepath.Join(scripts(t), script):         filepath.Join(dir, script),
		filepath.Join(scripts(t), "..", "lib.sh"): filepath.Join(root, "scripts", "lib.sh"),
	} {
		b, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		write(t, to, string(b))
	}
	return root, dir
}

// toolPath writes the stand-in tools, name to script body, and returns the
// PATH setting that finds them first.
func toolPath(t *testing.T, tools map[string]string) string {
	t.Helper()
	d := t.TempDir()
	for name, body := range tools {
		write(t, filepath.Join(d, name), "#!/bin/sh\n"+body)
		if err := os.Chmod(filepath.Join(d, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return "PATH=" + d + string(os.PathListSeparator) + os.Getenv("PATH")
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

// A host with SEV and SEV-ES but not SNP is ready for the default guests, and
// is refused for an SNP guest, naming the CPU flag that is absent and the
// kvm_amd parameter that is off.
func TestAmdSev_HostRecordSEVOnlyHost(t *testing.T) {
	root, klog := sevRoot(t)
	sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog}).
		want(t, 0, "AMD EPYC 7302", "amd-sev: ready")
	r := sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog, "AMDSEV_GUESTS=snp"})
	r.want(t, 2, "cannot run", "the sev_snp CPU flag", "kvm_amd sev_snp=Y")
	if strings.Contains(r.stderr, "sev_es CPU flag") {
		t.Errorf("an SNP-only request named SEV-ES as missing: %s", r.stderr)
	}
}

// A CPU record without a stepping prints it as unknown and leaves a ready host
// ready: the stepping is recorded, not required.
func TestAmdSev_HostRecordReadyWithoutAStepping(t *testing.T) {
	root, klog := snpRoot(t)
	cpuinfo := filepath.Join(root, "proc", "cpuinfo")
	b, err := os.ReadFile(cpuinfo)
	if err != nil {
		t.Fatal(err)
	}
	without := strings.Replace(string(b), "stepping\t: 1\n", "", 1)
	if without == string(b) {
		t.Fatal("the fixture has no stepping to remove")
	}
	write(t, cpuinfo, without)
	sh(t, "host-record.sh", []string{"AMDSEV_ROOT=" + root, "AMDSEV_KLOG=" + klog}).
		want(t, 0, "cpu stepping: unknown\n", "amd-sev: ready\n")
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
		want(t, 2, "cannot run", "an AMD CPU: vendor_id is GenuineIntel", "the sev CPU flag", "the sev_es CPU flag", "/dev/kvm", "kvm_amd sev=Y", "kvm_amd sev_es=Y", "/dev/sev")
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

// pinPackages writes a pins.sh into dir that pins the packages OVMF, KERNEL and
// MODULES, name to content, and returns the snapshot directory that serves
// each as <name>.deb.
func pinPackages(t *testing.T, dir string, packages map[string]string) (snap string) {
	t.Helper()
	snap = t.TempDir()
	pins := "MODULES_LOAD=\"kernel/first.ko kernel/second.ko\"\nOVMF_FILE=ovmf.fd\nKERNEL_FILE=vmlinuz\n" +
		"KERNEL_VERSION=1-test\nKERNEL_PKG_VERSION=1\nOVMF_VERSION=1\nQEMU_VERSION=1\nQEMU_URL_DEFAULT=none\nAMDSEV_SNAPSHOT_DEFAULT=none\n"
	for name, content := range packages {
		write(t, filepath.Join(snap, name+".deb"), content)
		pins += name + "_DEB=" + name + ".deb\n" + name + "_SHA256=" + digest(content) + "\n"
	}
	write(t, filepath.Join(dir, "pins.sh"), pins)
	return snap
}

// digest is the sha256 of content in hex.
func digest(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// TestAmdSev_GuestImageRefusesAMismatchedInput serves a file of the wrong
// content where each package of the real pins.sh should be, and then, under
// pins of its own, where one package should be while the other two match. Each
// refusal comes before any package is unpacked.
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
	const bogus = "not the pinned package\n"
	r := sh(t, "guest-image.sh", []string{"AMDSEV_CACHE=" + t.TempDir(), "AMDSEV_SNAPSHOT=file://" + snap}, "--dry-run", "inputs")
	r.want(t, 0)
	for _, line := range strings.Split(r.stdout, "\n") {
		f := strings.Fields(line)
		for _, w := range f {
			if strings.HasSuffix(w, ".deb") && strings.HasPrefix(w, "file://") {
				write(t, strings.TrimPrefix(w, "file://"), bogus)
			}
		}
	}
	// The kit checks for dpkg-deb before it fetches. A stand-in on PATH lets
	// the test run where the host has none, and fails if extraction is reached
	// past the refused digest.
	path := toolPath(t, map[string]string{"dpkg-deb": "echo \"dpkg-deb reached past a refused digest: $*\" >&2\nexit 3\n"})
	r = sh(t, "guest-image.sh", []string{"AMDSEV_CACHE=" + t.TempDir(), "AMDSEV_SNAPSHOT=file://" + snap, path}, "inputs")
	r.want(t, 2, digest(bogus), "refusing it")
	if strings.Contains(r.stderr, "dpkg-deb reached") {
		t.Errorf("the kit extracted a package after refusing its digest:\n%s", r.stderr)
	}

	for _, name := range []string{"OVMF", "KERNEL", "MODULES"} {
		t.Run("only "+name, func(t *testing.T) {
			root, dir := checkout(t, "guest-image.sh")
			packages := map[string]string{"OVMF": "firmware\n", "KERNEL": "kernel\n", "MODULES": "modules\n"}
			snap := pinPackages(t, dir, packages)
			deb := filepath.Join(snap, name+".deb")
			write(t, deb, bogus)
			r := shIn(t, root, filepath.Join(dir, "guest-image.sh"), []string{"AMDSEV_CACHE=" + t.TempDir(), "AMDSEV_SNAPSHOT=file://" + snap, path}, "inputs")
			r.want(t, 2, "file://"+deb+": sha256 "+digest(bogus)+", pinned "+digest(packages[name])+"; refusing it")
			if strings.Contains(r.stderr, "dpkg-deb reached") {
				t.Errorf("the kit extracted a package after refusing the digest of %s:\n%s", name, r.stderr)
			}
		})
	}
}

// TestAmdSev_GuestImageInputsKeepsTheKitOnFailure runs the inputs step over a
// kit an earlier run built, against packages that lack the second module: the
// step fails naming it and the kit keeps every file it had, so no later step
// boots a new kernel with part of its modules. With the module back, the step
// replaces the kernel, the firmware and the modules together.
func TestAmdSev_GuestImageInputsKeepsTheKitOnFailure(t *testing.T) {
	root, dir := checkout(t, "guest-image.sh")
	// A package here is a file naming the tree it unpacks to.
	tree := t.TempDir()
	deb := tree + "\n"
	snap := pinPackages(t, dir, map[string]string{"OVMF": deb, "KERNEL": deb, "MODULES": deb})
	modules := filepath.Join(tree, "usr", "lib", "modules", "1-test", "kernel")
	release := func(version string) {
		for _, f := range []string{filepath.Join(tree, "ovmf.fd"), filepath.Join(tree, "vmlinuz"), filepath.Join(modules, "first.ko"), filepath.Join(modules, "second.ko")} {
			write(t, f, version)
		}
	}
	cache := t.TempDir()
	kit := filepath.Join(cache, "kit")
	inputs := func() result {
		return shIn(t, root, filepath.Join(dir, "guest-image.sh"), []string{
			"AMDSEV_CACHE=" + cache, "AMDSEV_SNAPSHOT=file://" + snap,
			toolPath(t, map[string]string{"dpkg-deb": "read -r tree <\"$2\" && exec cp -R -- \"$tree/.\" \"$3\"\n"}),
		}, "inputs")
	}
	holds := func(version string) {
		t.Helper()
		want := map[string]string{
			"OVMF.amdsev.fd": version, "vmlinuz": version,
			"modules/1-first.ko": version, "modules/2-second.ko": version,
			"qemu-system-x86_64": "the qemu step's",
		}
		got := map[string]string{}
		if err := filepath.WalkDir(kit, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(kit, p)
			got[rel] = string(b)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, want) {
			t.Fatalf("kit holds %v, want %v", got, want)
		}
	}

	write(t, filepath.Join(kit, "qemu-system-x86_64"), "the qemu step's")
	release("old")
	inputs().want(t, 0, "2 modules")
	holds("old")

	release("new")
	if err := os.Remove(filepath.Join(modules, "second.ko")); err != nil {
		t.Fatal(err)
	}
	inputs().want(t, 2, "kernel/second.ko is not in MODULES.deb")
	holds("old")

	release("new")
	inputs().want(t, 0, "2 modules")
	holds("new")
	if _, err := os.Stat(kit + ".new"); !os.IsNotExist(err) {
		t.Errorf("the finished step left %s.new: %v", kit, err)
	}
}

// TestAmdSev_TaggedSuiteVets vets the hardware suite, whose amdsev tag keeps it
// out of every other vet. TestAmdSev_GuestImageInitrdModes already compiles the
// suite off hardware; this adds the vet, not the first compile. GOWORK,
// CGO_ENABLED, GOOS and GOARCH are what guest-image.sh builds the suite with;
// GOPROXY=off keeps the vet offline.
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

// TestAmdSev_GuestImageInitrdRefusesAKitWithoutModules removes the kit's
// modules, as an inputs step stopped between its renames leaves it: the initrd
// step refuses the kit and keeps the initrd it had.
func TestAmdSev_GuestImageInitrdRefusesAKitWithoutModules(t *testing.T) {
	cache := t.TempDir()
	kit := filepath.Join(cache, "kit")
	for _, name := range []string{"OVMF.amdsev.fd", "vmlinuz", "initrd.img", "modules/1-sev-guest.ko"} {
		write(t, filepath.Join(kit, name), "earlier")
	}
	if err := os.RemoveAll(filepath.Join(kit, "modules")); err != nil {
		t.Fatal(err)
	}
	sh(t, "guest-image.sh", []string{"AMDSEV_CACHE=" + cache}, "initrd").
		want(t, 2, filepath.Join(kit, "modules")+" is missing", "run the inputs step first")
	if b, err := os.ReadFile(filepath.Join(kit, "initrd.img")); err != nil || string(b) != "earlier" {
		t.Errorf("the refused step changed initrd.img: %q, %v", b, err)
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
		t.Run(tc.name, func(t *testing.T) {
			sh(t, "host-scan.sh", []string{"AMDSEV_HOSTSCAN=/bin/false"}, tc.args...).want(t, 2)
		})
	}
}

// TestAmdSev_HostScanPassesTheHelpersStatus runs host-scan.sh on this test's
// own process with a fake helper that exits with a chosen status. The helper
// prints its argument count too: the pid and the needle are two arguments.
func TestAmdSev_HostScanPassesTheHelpersStatus(t *testing.T) {
	for _, code := range []int{0, 1, 2} {
		helper := filepath.Join(t.TempDir(), "scan")
		if err := os.WriteFile(helper, []byte("#!/bin/sh\necho \"helper, $# arguments: $*\"\nexit "+strconv.Itoa(code)+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		pid := strconv.Itoa(os.Getpid())
		r := sh(t, "host-scan.sh", []string{"AMDSEV_HOSTSCAN=" + helper}, pid, "00ff")
		r.want(t, code, "helper, 2 arguments: "+pid+" 00ff\n")
	}
}

// TestAmdSev_HostScanBuildsTheModuleScanner runs host-scan.sh with a stand-in
// go: without AMDSEV_HOSTSCAN it builds the module's scanner,
// backends/amdsev/integration/cmd/amdsev-hostscan, once and offline, and exits
// with the scanner's status; with it, it builds nothing. Either scanner gets
// the pid and the needle as two arguments. A failed build is an error. The
// scanner's own tests cover what it builds; this checks where it comes from and
// how it is called.
func TestAmdSev_HostScanBuildsTheModuleScanner(t *testing.T) {
	module, err := filepath.EvalSymlinks(filepath.Join(scripts(t), "..", "..", "backends", "amdsev", "integration"))
	if err != nil {
		t.Fatal(err)
	}
	pid := strconv.Itoa(os.Getpid())
	// scan runs host-scan.sh under env with a stand-in go that records its call
	// and then runs then, where $out is the path after -o. It returns the
	// record too, which is empty when go did not run.
	scan := func(t *testing.T, then string, env ...string) (r result, calls string) {
		t.Helper()
		record := filepath.Join(t.TempDir(), "calls")
		write(t, record, "")
		goTool := `out= args= prev=
for a in "$@"; do
  if [ "$prev" = -o ]; then out=$a; else args="$args $a"; fi
  prev=$a
done
echo "go$args in $(pwd -P) GOWORK=$GOWORK GOPROXY=$GOPROXY GOFLAGS=$GOFLAGS" >>"${RECORD:?}"
` + then
		r = sh(t, "host-scan.sh", append([]string{
			toolPath(t, map[string]string{"go": goTool}), "RECORD=" + record, "TMPDIR=" + t.TempDir(),
		}, env...), pid, "00ff")
		b, err := os.ReadFile(record)
		if err != nil {
			t.Fatal(err)
		}
		return r, string(b)
	}
	build := func(code int) string {
		return `printf '#!/bin/sh\necho "built scanner, $# arguments: $*"\nexit ` + strconv.Itoa(code) + `\n' >"${out:?}" && chmod 700 "$out"` + "\n"
	}
	wantCall := "go build -o ./cmd/amdsev-hostscan in " + module + " GOWORK=off GOPROXY=off GOFLAGS=-mod=readonly\n"

	for _, code := range []int{0, 1, 2} {
		t.Run("unset, scanner exits "+strconv.Itoa(code), func(t *testing.T) {
			r, calls := scan(t, build(code))
			if calls != wantCall {
				t.Errorf("without AMDSEV_HOSTSCAN the script must build the module's scanner once, offline: go calls %q, want %q", calls, wantCall)
			}
			r.want(t, code, "built scanner, 2 arguments: "+pid+" 00ff\n")
		})
	}
	t.Run("set", func(t *testing.T) {
		given := filepath.Join(t.TempDir(), "scan")
		if err := os.WriteFile(given, []byte("#!/bin/sh\necho \"given scanner, $# arguments: $*\"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		r, calls := scan(t, build(0), "AMDSEV_HOSTSCAN="+given)
		if calls != "" {
			t.Errorf("the script built a scanner although AMDSEV_HOSTSCAN is set: go calls %q", calls)
		}
		r.want(t, 0, "given scanner, 2 arguments: "+pid+" 00ff\n")
	})
	t.Run("the build fails", func(t *testing.T) {
		r, _ := scan(t, "exit 1\n")
		r.want(t, 2, "cannot build")
	})
}

func TestAmdSev_RunRefusesArguments(t *testing.T) {
	sh(t, "run.sh", nil, "extra").want(t, 2)
}

// TestAmdSev_RunStopsAtTheHostRecord is what make integration-test-amd-sev
// does on a host that cannot run the listed guests, here the default sev and
// sev-es on one without SEV-ES: step 1 fails and names what is missing. A guest
// that is not a known mode is refused too.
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

// runToStep4 runs run.sh from work under env up to step 4, the scripts it
// calls, go and sudo replaced by stand-ins, and returns the AMDSEV_RESULTS the
// host test binary was handed. The run must succeed.
func runToStep4(t *testing.T, work string, env ...string) string {
	t.Helper()
	root, dir := checkout(t, "run.sh")
	write(t, filepath.Join(dir, "host-record.sh"), "echo recorded\n")
	write(t, filepath.Join(dir, "guest-image.sh"), "exit 0\n")
	if err := os.MkdirAll(filepath.Join(root, "backends", "amdsev", "integration"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := toolPath(t, map[string]string{
		// What go builds with -o is a program that prints what it was handed.
		"go": `while [ "$#" -gt 0 ]; do
  if [ "$1" = -o ]; then
    printf '#!/bin/sh\necho "handed:$AMDSEV_RESULTS"\n' >"$2" && chmod 700 "$2"
  fi
  shift
done
`,
		"sudo": "[ \"$1 $2\" = \"-n --\" ] || exit 9\nshift 2\nexec \"$@\"\n",
	})
	r := shIn(t, work, filepath.Join(dir, "run.sh"), append(env, path))
	r.want(t, 0, "handed:")
	_, handed, _ := strings.Cut(r.stdout, "handed:")
	return strings.TrimSpace(handed)
}

// TestAmdSev_RunMakesTheResultsPathAbsolute runs run.sh with a relative
// AMDSEV_RESULTS. Step 4 starts the host test binary from inside the results
// directory, so the path the binary is handed must be absolute and name it.
func TestAmdSev_RunMakesTheResultsPathAbsolute(t *testing.T) {
	handed := runToStep4(t, t.TempDir(), "AMDSEV_CACHE="+t.TempDir(), "AMDSEV_RESULTS=out")
	if !filepath.IsAbs(handed) {
		t.Fatalf("the host test binary was handed AMDSEV_RESULTS=%q, want an absolute path", handed)
	}
	if b, err := os.ReadFile(filepath.Join(handed, "host-record.txt")); err != nil || string(b) != "recorded\n" {
		t.Errorf("AMDSEV_RESULTS=%s is not the results directory: host-record.txt %q, %v", handed, b, err)
	}
}

// TestAmdSev_RunIgnoresCDPATH exports a CDPATH whose directory holds the same
// relative names as the caller's: run.sh must use the caller's directories and
// leave the other ones' files alone, since it empties the results directory.
func TestAmdSev_RunIgnoresCDPATH(t *testing.T) {
	for _, tc := range []struct {
		name, results string // results is relative to the working directory
		env           []string
	}{
		{"results", "out", []string{"AMDSEV_CACHE=" + t.TempDir(), "AMDSEV_RESULTS=out"}},
		{"cache", "cache/results", []string{"AMDSEV_CACHE=cache"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decoy := t.TempDir()
			kept := filepath.Join(decoy, tc.results, "kept")
			write(t, kept, "not the run's")
			work, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			// Checked however the run ends.
			defer func() {
				if b, err := os.ReadFile(kept); err != nil || string(b) != "not the run's" {
					t.Errorf("the run touched the directory CDPATH names: %q, %v", b, err)
				}
			}()
			handed := runToStep4(t, work, append(tc.env, "CDPATH="+decoy)...)
			if want := filepath.Join(work, tc.results); handed != want {
				t.Errorf("the host test binary was handed AMDSEV_RESULTS=%q, want %q", handed, want)
			}
		})
	}
}

// Step 4 runs under sudo when the caller is not root, and sudo's secure_path
// need not hold go: run.sh must build amdsev-hostscan before that step and
// hand host-scan.sh its absolute path in AMDSEV_HOSTSCAN, so nothing under
// sudo builds. This reads the script and does not run it.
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

// cloudAccount and cloudCeiling are values no message of the scripts contains.
const (
	cloudAccount = "account-needle-1"
	cloudCeiling = "ceiling-needle-2"
)

// cloudConfig runs cloud-config.sh with args under env and returns its result
// with what it wrote to the step output and the job summary.
func cloudConfig(t *testing.T, env []string, args ...string) (r result, output, summary string) {
	t.Helper()
	d := t.TempDir()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(d, name))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return string(b)
	}
	r = sh(t, "cloud-config.sh", append([]string{
		"GITHUB_OUTPUT=" + filepath.Join(d, "output"), "GITHUB_STEP_SUMMARY=" + filepath.Join(d, "summary"),
	}, env...), args...)
	return r, read("output"), read("summary")
}

// TestAmdSev_CloudConfigDecides: with nothing configured the provider guest
// does not run and the log and the summary say so; with both variables set it
// runs. Neither value is printed or written.
func TestAmdSev_CloudConfigDecides(t *testing.T) {
	for name, env := range map[string][]string{
		"neither": nil,
		"empty":   {"AMD_SEV_CLOUD_ACCOUNT=", "AMD_SEV_CLOUD_COST_CEILING="},
	} {
		t.Run(name, func(t *testing.T) {
			r, output, summary := cloudConfig(t, env)
			r.want(t, 0)
			if output != "run=false\n" {
				t.Errorf("step output %q, want run=false", output)
			}
			const sentence = "the cloud acceptance is not configured and did not run: set the repository variables AMD_SEV_CLOUD_ACCOUNT and AMD_SEV_CLOUD_COST_CEILING\n"
			if want := "::notice title=SEV-SNP provider guest::" + sentence; r.stdout != want {
				t.Errorf("stdout %q, want %q", r.stdout, want)
			}
			if summary != sentence {
				t.Errorf("job summary %q, want %q", summary, sentence)
			}
		})
	}
	t.Run("both", func(t *testing.T) {
		r, output, summary := cloudConfig(t, []string{"AMD_SEV_CLOUD_ACCOUNT=" + cloudAccount, "AMD_SEV_CLOUD_COST_CEILING=" + cloudCeiling})
		r.want(t, 0)
		if output != "run=true\n" {
			t.Errorf("step output %q, want run=true", output)
		}
		if summary != "" {
			t.Errorf("job summary %q, want none", summary)
		}
		all := r.stdout + r.stderr + output + summary
		for _, absent := range []string{"::notice", cloudAccount, cloudCeiling} {
			if strings.Contains(all, absent) {
				t.Errorf("a configured run printed or wrote %q:\n%s", absent, all)
			}
		}
	})
}

// TestAmdSev_CloudConfigRefusals: a half-configured job is a defect, not a
// skip, and the script fails naming GITHUB_OUTPUT or GITHUB_STEP_SUMMARY when
// that one is not set. No refusal writes a verdict, and a refused argument
// writes nothing to either file. The script refuses an argument before it
// checks GITHUB_OUTPUT.
func TestAmdSev_CloudConfigRefusals(t *testing.T) {
	settings := map[string][]string{
		"not configured": nil,
		"configured":     {"AMD_SEV_CLOUD_ACCOUNT=" + cloudAccount, "AMD_SEV_CLOUD_COST_CEILING=" + cloudCeiling},
	}
	for _, tc := range []struct{ name, set, value, missing string }{
		{"only the account", "AMD_SEV_CLOUD_ACCOUNT", cloudAccount, "AMD_SEV_CLOUD_COST_CEILING"},
		{"only the ceiling", "AMD_SEV_CLOUD_COST_CEILING", cloudCeiling, "AMD_SEV_CLOUD_ACCOUNT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, output, summary := cloudConfig(t, []string{tc.set + "=" + tc.value})
			r.want(t, 2, "::error title=SEV-SNP provider guest::"+tc.missing+" is not set")
			if strings.Contains(output, "run=") {
				t.Errorf("a refused configuration wrote a verdict: %q", output)
			}
			if all := r.stdout + r.stderr + output + summary; strings.Contains(all, tc.value) {
				t.Errorf("the refusal shows the value of %s:\n%s", tc.set, all)
			}
		})
	}
	for name, env := range settings {
		t.Run("an argument, "+name, func(t *testing.T) {
			r, output, summary := cloudConfig(t, env, "extra")
			if output != "" {
				t.Errorf("the script wrote to GITHUB_OUTPUT before it refused an argument: %q", output)
			}
			if summary != "" {
				t.Errorf("the script wrote to GITHUB_STEP_SUMMARY before it refused an argument: %q", summary)
			}
			r.want(t, 2, "usage")
		})
	}
	t.Run("an argument, no GITHUB_OUTPUT", func(t *testing.T) {
		summary := filepath.Join(t.TempDir(), "summary")
		write(t, summary, "")
		r := sh(t, "cloud-config.sh", []string{"GITHUB_STEP_SUMMARY=" + summary}, "extra")
		b, err := os.ReadFile(summary)
		if err != nil {
			t.Fatal(err)
		}
		if len(b) != 0 {
			t.Errorf("the script wrote to GITHUB_STEP_SUMMARY before it refused an argument: %q", b)
		}
		r.want(t, 2, "usage")
	})
	for missing, given := range map[string]string{
		"GITHUB_OUTPUT":       "GITHUB_STEP_SUMMARY",
		"GITHUB_STEP_SUMMARY": "GITHUB_OUTPUT",
	} {
		for name, env := range settings {
			t.Run("no "+missing+", "+name, func(t *testing.T) {
				file := filepath.Join(t.TempDir(), "file")
				write(t, file, "")
				r := sh(t, "cloud-config.sh", append([]string{given + "=" + file}, env...))
				b, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(b), "run=") {
					t.Errorf("the script wrote a verdict to %s before it refused a missing %s: %q", given, missing, b)
				}
				r.want(t, 1, missing+" is not set")
			})
		}
	}
}

// TestAmdSev_CloudRunNeedsAProvider: a configured job cannot pass while no
// provider is supported.
func TestAmdSev_CloudRunNeedsAProvider(t *testing.T) {
	for name, env := range map[string][]string{
		"not configured": nil,
		"configured":     {"AMD_SEV_CLOUD_ACCOUNT=" + cloudAccount, "AMD_SEV_CLOUD_COST_CEILING=" + cloudCeiling},
	} {
		t.Run(name, func(t *testing.T) {
			sh(t, "cloud-run.sh", env).want(t, 1, "no cloud provider is supported yet")
		})
	}
	sh(t, "cloud-run.sh", nil, "extra").want(t, 2, "usage")
}
