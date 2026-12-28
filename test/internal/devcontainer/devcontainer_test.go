// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build integration

package devcontainer

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// lookup is a getenv over a fixed map.
func lookup(env map[string]string) func(string) string {
	return func(name string) string { return env[name] }
}

func TestEnvUint64(t *testing.T) {
	const name = "GO_ENCLAVE_IT_TEST_UINT"
	for _, tc := range []struct {
		val     string
		want    uint64
		wantErr string
	}{
		{val: "65536", want: 65536},
		{val: "", wantErr: `GO_ENCLAVE_IT_TEST_UINT="": want a positive integer (set by compose.yaml)`},
		{val: "0", wantErr: `GO_ENCLAVE_IT_TEST_UINT="0": want a positive integer (set by compose.yaml)`},
		{val: "-1", wantErr: `GO_ENCLAVE_IT_TEST_UINT="-1": want a positive integer (set by compose.yaml)`},
		{val: "64k", wantErr: `GO_ENCLAVE_IT_TEST_UINT="64k": want a positive integer (set by compose.yaml)`},
		{val: "0x4000000", wantErr: `GO_ENCLAVE_IT_TEST_UINT="0x4000000": want a positive integer (set by compose.yaml)`},
		{val: "1_000", wantErr: `GO_ENCLAVE_IT_TEST_UINT="1_000": want a positive integer (set by compose.yaml)`},
		{val: "9223372036854775808", want: 1 << 63},
		{val: "18446744073709551615", want: 1<<64 - 1},
		{val: "18446744073709551616", wantErr: `GO_ENCLAVE_IT_TEST_UINT="18446744073709551616": want a positive integer (set by compose.yaml)`},
	} {
		t.Run(tc.val, func(t *testing.T) {
			got, err := envUint64(lookup(map[string]string{name: tc.val}), name)
			checkResult(t, got, err, tc.want, tc.wantErr)
		})
	}
}

func TestEnvInt64(t *testing.T) {
	const name = "GO_ENCLAVE_IT_TEST_INT"
	for _, tc := range []struct {
		val     string
		want    int64
		wantErr string
	}{
		{val: "1048576", want: 1048576},
		{val: "", wantErr: `GO_ENCLAVE_IT_TEST_INT="": want a positive integer (set by compose.yaml)`},
		{val: "0", wantErr: `GO_ENCLAVE_IT_TEST_INT="0": want a positive integer (set by compose.yaml)`},
		{val: "-5", wantErr: `GO_ENCLAVE_IT_TEST_INT="-5": want a positive integer (set by compose.yaml)`},
		{val: "1MiB", wantErr: `GO_ENCLAVE_IT_TEST_INT="1MiB": want a positive integer (set by compose.yaml)`},
		{val: "0x4000000", wantErr: `GO_ENCLAVE_IT_TEST_INT="0x4000000": want a positive integer (set by compose.yaml)`},
		{val: "1_000", wantErr: `GO_ENCLAVE_IT_TEST_INT="1_000": want a positive integer (set by compose.yaml)`},
		{val: "9223372036854775807", want: 1<<63 - 1},
		{val: "9223372036854775808", wantErr: `GO_ENCLAVE_IT_TEST_INT="9223372036854775808": want a positive integer (set by compose.yaml)`},
		{val: "18446744073709551616", wantErr: `GO_ENCLAVE_IT_TEST_INT="18446744073709551616": want a positive integer (set by compose.yaml)`},
	} {
		t.Run(tc.val, func(t *testing.T) {
			t.Setenv(name, tc.val)
			got, err := EnvInt64(name)
			checkResult(t, got, err, tc.want, tc.wantErr)
		})
	}
}

func TestCheckFIPS(t *testing.T) {
	for _, tc := range []struct {
		name              string
		mode, module      string
		enabled, enforced bool
		version           string
		want              string
	}{
		{name: "off clean", mode: "off", module: "off", version: "latest"},
		{name: "only clean, pinned", mode: "only", module: "v1.26.0", enabled: true, enforced: true, version: "v1.26.0"},
		{name: "only clean, latest", mode: "only", module: "latest", enabled: true, enforced: true, version: "latest"},
		{name: "off but enabled", mode: "off", module: "off", enabled: true, version: "latest",
			want: "GO_ENCLAVE_IT_FIPS_MODE=off but FIPS 140-3 mode is enabled: the default run must use Go's defaults"},
		{name: "off but a module", mode: "off", module: "v1.26.0", version: "latest",
			want: `GO_ENCLAVE_IT_FIPS_MODE=off but GO_ENCLAVE_IT_FIPS_MODULE="v1.26.0": want "off" (set by compose.yaml)`},
		{name: "off, module unset", mode: "off", version: "latest",
			want: `GO_ENCLAVE_IT_FIPS_MODE=off but GO_ENCLAVE_IT_FIPS_MODULE="": want "off" (set by compose.yaml)`},
		{name: "only but disabled", mode: "only", module: "v1.26.0", version: "v1.26.0",
			want: "GO_ENCLAVE_IT_FIPS_MODE=only but fips140.Enabled()=false Enforced()=false: GOFIPS140=v1.26.0 and GODEBUG=fips140=only did not reach the test binary"},
		{name: "only but not enforced", mode: "only", module: "latest", enabled: true, version: "latest",
			want: "GO_ENCLAVE_IT_FIPS_MODE=only but fips140.Enabled()=true Enforced()=false: GOFIPS140=latest and GODEBUG=fips140=only did not reach the test binary"},
		{name: "only, enforced but not enabled", mode: "only", module: "latest", enforced: true, version: "latest",
			want: "GO_ENCLAVE_IT_FIPS_MODE=only but fips140.Enabled()=false Enforced()=true: GOFIPS140=latest and GODEBUG=fips140=only did not reach the test binary"},
		{name: "pinned promised, latest linked", mode: "only", module: "v1.26.0", enabled: true, enforced: true, version: "latest",
			want: `GO_ENCLAVE_IT_FIPS_MODULE="v1.26.0" but fips140.Version()="latest": the test binary is not built on the promised module`},
		{name: "latest promised, pinned linked", mode: "only", module: "latest", enabled: true, enforced: true, version: "v1.26.0",
			want: `GO_ENCLAVE_IT_FIPS_MODULE="latest" but fips140.Version()="v1.26.0": the test binary is not built on the promised module`},
		{name: "only, module unset", mode: "only", enabled: true, enforced: true, version: "latest",
			want: `GO_ENCLAVE_IT_FIPS_MODULE="" but fips140.Version()="latest": the test binary is not built on the promised module`},
		{name: "empty", mode: "",
			want: `GO_ENCLAVE_IT_FIPS_MODE="": want "off" or "only" (set by compose.yaml and the Makefile)`},
		{name: "on", mode: "on",
			want: `GO_ENCLAVE_IT_FIPS_MODE="on": want "off" or "only" (set by compose.yaml and the Makefile)`},
		{name: "upper case", mode: "ONLY", module: "latest", enabled: true, enforced: true, version: "latest",
			want: `GO_ENCLAVE_IT_FIPS_MODE="ONLY": want "off" or "only" (set by compose.yaml and the Makefile)`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := checkFIPS(inputs{
				getenv:       lookup(map[string]string{EnvFIPSMode: tc.mode, EnvFIPSModule: tc.module}),
				fipsEnabled:  tc.enabled,
				fipsEnforced: tc.enforced,
				fipsVersion:  tc.version,
			})
			if got != tc.want {
				t.Errorf("checkFIPS() = %q, want %q", got, tc.want)
			}
		})
	}
}

const cleanStatus = "Name:\tdevcontainer.test\nUid:\t1000\t1000\t1000\t1000\n" +
	"CapInh:\t0000000000000000\nCapPrm:\t0000000000000000\nCapEff:\t0000000000000000\n" +
	"CapBnd:\t0000000000000000\nCapAmb:\t0000000000000000\nNoNewPrivs:\t1\nSeccomp:\t2\n"

// clean is the posture compose.yaml declares; each case changes one thing.
func clean() (map[string]string, inputs) {
	env := map[string]string{
		envDevcontainer: "1",
		EnvMemlockBytes: "67108864",
		EnvCoreBytes:    "1048576",
		EnvFIPSMode:     "off",
		EnvFIPSModule:   "off",
	}
	return env, inputs{
		status:      cleanStatus,
		euid:        1000,
		memlock:     unix.Rlimit{Cur: 67108864, Max: 67108864},
		fipsVersion: "latest",
	}
}

// withStatus replaces the value of the field line of cleanStatus.
func withStatus(field, value string) string {
	var b strings.Builder
	for line := range strings.Lines(cleanStatus) {
		if k, _, _ := strings.Cut(line, ":"); k == field {
			line = field + ":\t" + value + "\n"
		}
		b.WriteString(line)
	}
	return b.String()
}

// withoutStatus drops the field line from cleanStatus.
func withoutStatus(field string) string {
	var b strings.Builder
	for line := range strings.Lines(cleanStatus) {
		if k, _, _ := strings.Cut(line, ":"); k != field {
			b.WriteString(line)
		}
	}
	return b.String()
}

func TestProblemsFrom(t *testing.T) {
	const capsAll = "000001ffffffffff"
	for _, tc := range []struct {
		name   string
		change func(env map[string]string, in *inputs)
		want   []string
	}{
		{name: "clean", change: func(map[string]string, *inputs) {}},
		{name: "fips only clean", change: func(env map[string]string, in *inputs) {
			env[EnvFIPSMode], env[EnvFIPSModule] = "only", "v1.26.0"
			in.fipsEnabled, in.fipsEnforced, in.fipsVersion = true, true, "v1.26.0"
		}},
		{name: "fips module differs", change: func(env map[string]string, in *inputs) {
			env[EnvFIPSMode], env[EnvFIPSModule] = "only", "v1.26.0"
			in.fipsEnabled, in.fipsEnforced = true, true
		}, want: []string{`GO_ENCLAVE_IT_FIPS_MODULE="v1.26.0" but fips140.Version()="latest": the test binary is not built on the promised module`}},
		{name: "not the devcontainer", change: func(env map[string]string, in *inputs) {
			env[envDevcontainer] = "0"
			in.euid = 0 // nothing else is checked
		}, want: []string{"GO_ENCLAVE_IT_DEVCONTAINER is not 1: not running in build/docker/devcontainer"}},
		{name: "root", change: func(_ map[string]string, in *inputs) { in.euid = 0 },
			want: []string{"running as root: the devcontainer runs as an unprivileged user"}},
		{name: "CapEff without CAP_IPC_LOCK", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapEff", "0000000000000400")
		}, want: []string{"CapEff = 0x400, want 0 (compose.yaml drops ALL capabilities)"}},
		{name: "CapPrm holds CAP_IPC_LOCK", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapPrm", "0000000000004000")
		}, want: []string{
			"CapPrm = 0x4000, want 0 (compose.yaml drops ALL capabilities)",
			"CapPrm holds CAP_IPC_LOCK: RLIMIT_MEMLOCK would not bind and the admission tests would be vacuous",
		}},
		{name: "CapBnd holds every capability", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapBnd", capsAll)
		}, want: []string{
			"CapBnd = 0x1ffffffffff, want 0 (compose.yaml drops ALL capabilities)",
			"CapBnd holds CAP_IPC_LOCK: RLIMIT_MEMLOCK would not bind and the admission tests would be vacuous",
		}},
		{name: "CapAmb non-zero", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapAmb", "0000000000000001")
		}, want: []string{"CapAmb = 0x1, want 0 (compose.yaml drops ALL capabilities)"}},
		{name: "CapInh without CAP_IPC_LOCK", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapInh", "0000000000000400")
		}, want: []string{"CapInh = 0x400, want 0 (compose.yaml drops ALL capabilities)"}},
		// Only an effective CAP_IPC_LOCK lifts RLIMIT_MEMLOCK, so an inheritable
		// one is refused without the vacuous-tests line.
		{name: "CapInh holds CAP_IPC_LOCK", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapInh", "0000000000004000")
		}, want: []string{"CapInh = 0x4000, want 0 (compose.yaml drops ALL capabilities)"}},
		{name: "CapEff malformed", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapEff", "zz")
		}, want: []string{`/proc/self/status CapEff="zz": strconv.ParseUint: parsing "zz": invalid syntax`}},
		{name: "CapAmb line missing", change: func(_ map[string]string, in *inputs) {
			in.status = withoutStatus("CapAmb")
		}, want: []string{"/proc/self/status has no CapAmb line"}},
		{name: "CapInh malformed", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("CapInh", "zz")
		}, want: []string{`/proc/self/status CapInh="zz": strconv.ParseUint: parsing "zz": invalid syntax`}},
		{name: "CapInh line missing", change: func(_ map[string]string, in *inputs) {
			in.status = withoutStatus("CapInh")
		}, want: []string{"/proc/self/status has no CapInh line"}},
		{name: "NoNewPrivs 0", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("NoNewPrivs", "0")
		}, want: []string{"NoNewPrivs is not set (compose.yaml: no-new-privileges)"}},
		{name: "NoNewPrivs line missing", change: func(_ map[string]string, in *inputs) {
			in.status = withoutStatus("NoNewPrivs")
		}, want: []string{"/proc/self/status has no NoNewPrivs line"}},
		{name: "NoNewPrivs malformed", change: func(_ map[string]string, in *inputs) {
			in.status = withStatus("NoNewPrivs", "yes")
		}, want: []string{`/proc/self/status NoNewPrivs="yes": strconv.ParseInt: parsing "yes": invalid syntax`}},
		{name: "status unreadable", change: func(_ map[string]string, in *inputs) {
			in.status, in.statusErr = "", errors.New("open /proc/self/status: permission denied")
		}, want: slices.Repeat([]string{"open /proc/self/status: permission denied"}, 6)},
		{name: "memlock soft differs", change: func(_ map[string]string, in *inputs) {
			in.memlock.Cur = 65536
		}, want: []string{"RLIMIT_MEMLOCK is 65536/67108864, want 67108864/67108864 (compose.yaml ulimits.memlock)"}},
		{name: "memlock hard differs", change: func(_ map[string]string, in *inputs) {
			in.memlock.Max = unix.RLIM_INFINITY
		}, want: []string{"RLIMIT_MEMLOCK is 67108864/18446744073709551615, want 67108864/67108864 (compose.yaml ulimits.memlock)"}},
		{name: "getrlimit fails", change: func(_ map[string]string, in *inputs) {
			in.memlockErr = unix.EPERM
		}, want: []string{"getrlimit(RLIMIT_MEMLOCK): operation not permitted"}},
		{name: "memlock env missing", change: func(env map[string]string, in *inputs) {
			delete(env, EnvMemlockBytes)
			in.memlockErr = unix.EPERM // not consulted without a figure to compare
		}, want: []string{`GO_ENCLAVE_IT_MEMLOCK_BYTES="": want a positive integer (set by compose.yaml)`}},
		{name: "memlock env zero", change: func(env map[string]string, _ *inputs) { env[EnvMemlockBytes] = "0" },
			want: []string{`GO_ENCLAVE_IT_MEMLOCK_BYTES="0": want a positive integer (set by compose.yaml)`}},
		{name: "memlock env non-numeric", change: func(env map[string]string, _ *inputs) { env[EnvMemlockBytes] = "64m" },
			want: []string{`GO_ENCLAVE_IT_MEMLOCK_BYTES="64m": want a positive integer (set by compose.yaml)`}},
		{name: "core env missing", change: func(env map[string]string, _ *inputs) { delete(env, EnvCoreBytes) },
			want: []string{`GO_ENCLAVE_IT_CORE_BYTES="": want a positive integer (set by compose.yaml)`}},
		{name: "core env zero", change: func(env map[string]string, _ *inputs) { env[EnvCoreBytes] = "0" },
			want: []string{`GO_ENCLAVE_IT_CORE_BYTES="0": want a positive integer (set by compose.yaml)`}},
		{name: "core env non-numeric", change: func(env map[string]string, _ *inputs) { env[EnvCoreBytes] = "1g" },
			want: []string{`GO_ENCLAVE_IT_CORE_BYTES="1g": want a positive integer (set by compose.yaml)`}},
		{name: "fips mode unset", change: func(env map[string]string, _ *inputs) { delete(env, EnvFIPSMode) },
			want: []string{`GO_ENCLAVE_IT_FIPS_MODE="": want "off" or "only" (set by compose.yaml and the Makefile)`}},
		{name: "fips only but disabled", change: func(env map[string]string, _ *inputs) {
			env[EnvFIPSMode], env[EnvFIPSModule] = "only", "latest"
		},
			want: []string{"GO_ENCLAVE_IT_FIPS_MODE=only but fips140.Enabled()=false Enforced()=false: GOFIPS140=latest and GODEBUG=fips140=only did not reach the test binary"}},
		{name: "fips off but enabled", change: func(_ map[string]string, in *inputs) { in.fipsEnabled = true },
			want: []string{"GO_ENCLAVE_IT_FIPS_MODE=off but FIPS 140-3 mode is enabled: the default run must use Go's defaults"}},
		{name: "every refusal at once", change: func(env map[string]string, in *inputs) {
			in.euid = 0
			in.status = "CapInh:\t0000000000000008\nCapPrm:\t0000000000000001\nCapEff:\t0000000000004000\n" +
				"CapBnd:\t0000000000000002\nCapAmb:\t0000000000000004\nNoNewPrivs:\t0\n"
			in.memlock.Cur = 1
			env[EnvCoreBytes] = "-1"
			env[EnvFIPSMode] = "on"
		}, want: []string{
			"running as root: the devcontainer runs as an unprivileged user",
			"CapEff = 0x4000, want 0 (compose.yaml drops ALL capabilities)",
			"CapEff holds CAP_IPC_LOCK: RLIMIT_MEMLOCK would not bind and the admission tests would be vacuous",
			"CapPrm = 0x1, want 0 (compose.yaml drops ALL capabilities)",
			"CapBnd = 0x2, want 0 (compose.yaml drops ALL capabilities)",
			"CapAmb = 0x4, want 0 (compose.yaml drops ALL capabilities)",
			"CapInh = 0x8, want 0 (compose.yaml drops ALL capabilities)",
			"NoNewPrivs is not set (compose.yaml: no-new-privileges)",
			"RLIMIT_MEMLOCK is 1/67108864, want 67108864/67108864 (compose.yaml ulimits.memlock)",
			`GO_ENCLAVE_IT_CORE_BYTES="-1": want a positive integer (set by compose.yaml)`,
			`GO_ENCLAVE_IT_FIPS_MODE="on": want "off" or "only" (set by compose.yaml and the Makefile)`,
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env, in := clean()
			tc.change(env, &in)
			in.getenv = lookup(env)
			if got := problemsFrom(in); !slices.Equal(got, tc.want) {
				t.Errorf("problemsFrom() =\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

func TestProblemsRefusesOutsideTheDevcontainer(t *testing.T) {
	for _, val := range []string{"", "0", "true"} {
		t.Run(val, func(t *testing.T) {
			t.Setenv(envDevcontainer, val)
			want := []string{"GO_ENCLAVE_IT_DEVCONTAINER is not 1: not running in build/docker/devcontainer"}
			if got := Problems(); !slices.Equal(got, want) {
				t.Errorf("Problems() = %q, want %q", got, want)
			}
		})
	}
}

func checkResult[T comparable](t *testing.T, got T, err error, want T, wantErr string) {
	t.Helper()
	if wantErr != "" {
		if err == nil || err.Error() != wantErr {
			t.Fatalf("err = %v, want %q", err, wantErr)
		}
		return
	}
	if err != nil || got != want {
		t.Fatalf("got %v, %v; want %v, nil", got, err, want)
	}
}
