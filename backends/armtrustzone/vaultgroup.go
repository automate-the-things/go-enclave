package armtrustzone

import (
	"bufio"
	"bytes"
	"os"
	"strconv"
	"strings"
)

// The group and account databases the vault group check reads.
const (
	groupFile  = "/etc/group"
	passwdFile = "/etc/passwd"
)

// Option configures [Connect].
type Option func(*config)

// config is what the options of one [Connect] call resolved to.
type config struct {
	vaultGID    uint32
	vaultGIDSet bool
	groupPath   string
	passwdPath  string
	euid        int
}

// WithVaultGroup names the dedicated group whose GROUP login opens the
// vault session. The group may have no member but the account of the
// process's effective uid: [Connect] reads the group and account databases
// and refuses with a [*VaultGroupError] when any other account is in the
// group, by its member list or by its primary gid. Every process the TEE
// reports in the group is one vault client and can list and fetch the
// group's items, so the vault's boundary is that service account.
//
// Without this option no vault session is opened, and every vault
// operation returns [ErrVaultGroupUnset]. The gid is never the caller's
// effective gid by default.
func WithVaultGroup(gid uint32) Option {
	return func(c *config) {
		c.vaultGID = gid
		c.vaultGIDSet = true
	}
}

// newConfig applies opts over the defaults.
func newConfig(opts []Option) config {
	c := config{groupPath: groupFile, passwdPath: passwdFile, euid: os.Geteuid()}
	for _, opt := range opts {
		if opt != nil {
			opt(&c)
		}
	}
	return c
}

// checkVaultGroup refuses, fail closed, unless the group gid has no
// member but the account of uid euid: no other name in the member list of
// any group record with gid and
// no other account whose primary gid is gid. A group that is not in the
// group database, or a database that cannot be read, is a refusal too.
func checkVaultGroup(gid uint32, euid int, groupPath, passwdPath string) error {
	groups, err := os.ReadFile(groupPath) //nolint:gosec // bound: the database path is configuration, not input
	if err != nil {
		return &VaultGroupError{GID: gid, Err: err}
	}
	accounts, err := os.ReadFile(passwdPath) //nolint:gosec // bound: the database path is configuration, not input
	if err != nil {
		return &VaultGroupError{GID: gid, Err: err}
	}
	group, members, found := findGroup(groups, gid)
	if !found {
		return &VaultGroupError{GID: gid, Err: errGroupNotFound}
	}
	self := ""
	var byPrimary []string
	scanRecords(accounts, func(f []string) {
		if len(f) < 4 {
			return
		}
		uid, uerr := strconv.ParseUint(f[2], 10, 32)
		pgid, gerr := strconv.ParseUint(f[3], 10, 32)
		if uerr == nil && euid >= 0 && uid == uint64(euid) && self == "" {
			self = f[0]
			return
		}
		if gerr == nil && pgid == uint64(gid) {
			byPrimary = append(byPrimary, f[0])
		}
	})
	for _, m := range members {
		if m != self {
			return &VaultGroupError{GID: gid, Group: group, Member: m}
		}
	}
	for _, name := range byPrimary {
		if name != self {
			return &VaultGroupError{GID: gid, Group: group, Member: name, Primary: true}
		}
	}
	return nil
}

// findGroup returns the name of the first group record with gid and the
// members every record with gid lists, since a member of any of them gets
// the gid.
func findGroup(db []byte, gid uint32) (name string, members []string, found bool) {
	scanRecords(db, func(f []string) {
		if len(f) < 4 {
			return
		}
		g, err := strconv.ParseUint(f[2], 10, 32)
		if err != nil || g != uint64(gid) {
			return
		}
		if !found {
			name, found = f[0], true
		}
		for _, m := range strings.Split(f[3], ",") {
			if m = strings.TrimSpace(m); m != "" {
				members = append(members, m)
			}
		}
	})
	return name, members, found
}

// scanRecords calls fn with the colon-separated fields of each record of
// a group or passwd database, skipping blank lines and comments.
func scanRecords(db []byte, fn func([]string)) {
	s := bufio.NewScanner(bytes.NewReader(db))
	s.Buffer(make([]byte, 0, 4096), len(db)+1)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fn(strings.Split(line, ":"))
	}
}
