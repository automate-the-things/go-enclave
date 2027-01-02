package armtrustzone

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testPasswd = `# accounts
root:x:0:0:root:/root:/bin/sh
svc:x:990:990::/var/lib/svc:/usr/sbin/nologin
alice:x:1000:1000::/home/alice:/bin/sh
`

func writeDB(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckVaultGroup(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		group   string
		passwd  string
		gid     uint32
		member  string
		primary bool
		cause   error
	}{
		{name: "sole member by primary gid", group: "vault:x:990:\n", passwd: testPasswd, gid: 990},
		{name: "sole member listed", group: "vault:x:991:svc\n", passwd: testPasswd, gid: 991},
		{name: "extra listed member", group: "vault:x:990:svc, alice\n", passwd: testPasswd, gid: 990, member: "alice"},
		{name: "extra account by primary gid", group: "vault:x:1000:\n", passwd: testPasswd, gid: 1000, member: "alice", primary: true},
		{name: "member in a second record with the gid", group: "vault:x:990:\nvault2:x:990:alice\n", passwd: testPasswd, gid: 990, member: "alice"},
		{name: "own account in a second record with the gid", group: "vault:x:990:\nvault2:x:990:svc\n", passwd: testPasswd, gid: 990},
		{name: "missing group", group: "other:x:5:\n", passwd: testPasswd, gid: 990, cause: errGroupNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := checkVaultGroup(tc.gid, 990, writeDB(t, "group", tc.group), writeDB(t, "passwd", tc.passwd))
			if tc.member == "" && tc.cause == nil {
				if err != nil {
					t.Fatalf("checkVaultGroup = %v; want nil", err)
				}
				return
			}
			var ge *VaultGroupError
			if !errors.As(err, &ge) || !errors.Is(err, ErrVaultGroupRefused) {
				t.Fatalf("checkVaultGroup = %v; want a *VaultGroupError", err)
			}
			if ge.GID != tc.gid || ge.Member != tc.member || ge.Primary != tc.primary {
				t.Errorf("refusal = %+v; want gid %d member %q primary %v", ge, tc.gid, tc.member, tc.primary)
			}
			if tc.cause != nil && !errors.Is(err, tc.cause) {
				t.Errorf("refusal = %v; want cause %v", err, tc.cause)
			}
			if tc.member != "" && (!strings.Contains(err.Error(), `"vault"`) || !strings.Contains(err.Error(), tc.member)) {
				t.Errorf("message %q names neither the group nor the member", err)
			}
		})
	}
}

func TestCheckVaultGroup_UnreadableDatabase(t *testing.T) {
	t.Parallel()
	missing := filepath.Join(t.TempDir(), "absent")
	group := writeDB(t, "group", "vault:x:990:\n")
	for _, paths := range [][2]string{{missing, writeDB(t, "passwd", testPasswd)}, {group, missing}} {
		err := checkVaultGroup(990, 990, paths[0], paths[1])
		if !errors.Is(err, ErrVaultGroupRefused) || !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("checkVaultGroup(%q, %q) = %v; want a refusal wrapping fs.ErrNotExist", paths[0], paths[1], err)
		}
	}
}

func TestCheckVaultGroup_UnknownOwnAccount(t *testing.T) {
	t.Parallel()
	// An effective uid with no account matches no member, so svc, in the
	// group by its primary gid, is refused as another account.
	err := checkVaultGroup(990, 4242, writeDB(t, "group", "vault:x:990:\n"), writeDB(t, "passwd", testPasswd))
	var ge *VaultGroupError
	if !errors.As(err, &ge) || ge.Member != "svc" || !ge.Primary {
		t.Fatalf("checkVaultGroup = %v; want svc refused by primary gid", err)
	}
}

func TestNewConfig(t *testing.T) {
	t.Parallel()
	c := newConfig(nil)
	if c.vaultGIDSet || c.groupPath != groupFile || c.passwdPath != passwdFile || c.euid != os.Geteuid() {
		t.Errorf("default config = %+v", c)
	}
	c = newConfig([]Option{nil, WithVaultGroup(0)})
	if !c.vaultGIDSet || c.vaultGID != 0 {
		t.Errorf("WithVaultGroup(0) config = %+v; want gid 0 set", c)
	}
}
