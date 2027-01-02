package backendtest

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/internal/memscan"
)

// errFake is the fakes' general failure, one no contract documents.
var errFake = errors.New("fake: planted failure")

// TestBackendConformance_Fake pins that the fake every broken fake is built
// from passes, so each finding below is its fault's alone.
func TestBackendConformance_Fake(t *testing.T) {
	cfg := swept(fakeConfig(faults{}))
	cfg.Logf = t.Logf
	if err := runFake(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	// One imported case is enough for a claimed Importer.
	oneImport := edit(fakeConfig(faults{}), func(c *Config) { c.Handles = c.Handles[1:] })
	if err := runFake(context.Background(), oneImport); err != nil {
		t.Fatalf("TestBackend with one imported case = %v", err)
	}
}

// TestBackendConformance_SignerKeys pins that a signer passes under every key
// type the suite verifies.
func TestBackendConformance_SignerKeys(t *testing.T) {
	for _, key := range []string{"rsa", "ed25519"} {
		t.Run(key, func(t *testing.T) {
			cfg := edit(fakeConfig(faults{signerKey: key}), func(c *Config) { c.Handles = c.Handles[1:3] })
			if err := runFake(context.Background(), cfg); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestBackendConformance_NonceReuseRejected pins that a backend refusing a
// reused nonce, as cipher.AEAD lets it, passes: the suite seals every time
// under a fresh nonce, concurrent calls included.
func TestBackendConformance_NonceReuseRejected(t *testing.T) {
	cfg := fakeConfig(faults{rejectsNonceReuse: true})
	if err := runFake(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	// The fake does refuse a reused nonce, so the pass above means something.
	defer releaseFakes()
	imp := newFake(faults{rejectsNonceReuse: true}).(enclave.Importer)
	h, err := imp.Import(context.Background(), randomBytes(materialBytes),
		enclave.WithPurpose(enclave.PurposeWrappingKey), enclave.WithAlgorithm(enclave.AlgorithmAES256GCM))
	if err != nil {
		t.Fatal(err)
	}
	a := h.(enclave.AEAD)
	nonce := make([]byte, a.NonceSize())
	if _, err := a.Seal(nil, nonce, []byte("x"), nil); err != nil {
		t.Fatalf("first Seal = %v", err)
	}
	if _, err := a.Seal(nil, nonce, []byte("x"), nil); !errors.Is(err, errNonceReused) {
		t.Fatalf("Seal with a reused nonce = %v, want errNonceReused", err)
	}
}

// TestBackendConformance_RetryableDestroy pins that a Destroy refused once
// with the documented retryable error, then completed, passes: only a nil
// return obliges the handle to be dead.
func TestBackendConformance_RetryableDestroy(t *testing.T) {
	if err := runFake(context.Background(), fakeConfig(faults{destroyRefusedOnce: true})); err != nil {
		t.Fatal(err)
	}
}

// TestBackendConformance_SweepCountsAHeldBorrow checks that a Sweep which
// returns at once but leaves a handle with a borrow open alive, reporting 0
// held, fails the Sweeper property.
func TestBackendConformance_SweepCountsAHeldBorrow(t *testing.T) {
	err := runFake(context.Background(), fakeConfig(faults{sweepHidesHeld: true}))
	const detail = "want it counted held"
	if !hasFinding(err, "Sweeper", detail) {
		t.Fatalf("TestBackend did not report property %q with detail %q: %v", "Sweeper", detail, err)
	}
}

// TestBackendConformance_BrokenFakesFail proves each check fails: every fake
// carries one defect, and the run must report the finding that names it: its
// property and the text of its detail.
func TestBackendConformance_BrokenFakesFail(t *testing.T) {
	tests := []struct {
		name     string
		property string
		// detail is text the finding for property must contain.
		detail string
		// also are further findings the same run must hold, each Detail a
		// text its finding must contain.
		also []PropertyError
		cfg  Config
	}{
		{name: "bad name", property: "backend identity", detail: "backend names are 1 to 64 bytes", cfg: fakeConfig(faults{badName: true})},
		{name: "backend capability overclaim", property: "backend capabilities are exact", detail: "Config claims backend capability", cfg: fakeConfig(faults{noSweep: true})},
		{name: "backend capability underclaim", property: "backend capabilities are exact", detail: "Config does not claim backend capability", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.BackendCapabilities = c.BackendCapabilities[:3]
		})},
		{name: "handle capability underclaim", property: "handle capabilities are exact", detail: "Config does not claim handle capability", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles[0].Capabilities = []enclave.Capability{enclave.CapabilityBytes, enclave.CapabilityFreeze}
		})},
		{name: "handle capability overclaim", property: "handle capabilities are exact", detail: "Config claims handle capability", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles[3].Capabilities = []enclave.Capability{enclave.CapabilityDecrypt, enclave.CapabilitySign}
		})},
		{name: "non pointer handle", property: "handle lifecycle", detail: "not a pointer to shared state", cfg: nonPointerConfig()},
		{name: "destroy leaves live", property: "handle lifecycle", detail: "returned nil and left the handle alive", also: []PropertyError{
			{Property: "Deriver", Detail: "Destroy of a derived handle returned"},
		}, cfg: fakeConfig(faults{destroyLeavesLive: true})},
		{name: "racing Destroy returns nil and leaves live", property: "concurrent use", detail: "Destroy during concurrent operations returned nil and left the handle alive", cfg: fakeConfig(faults{racingDestroyLeavesLive: true})},
		{name: "racing Destroy returns before the held borrow exits", property: "concurrent use", detail: "Destroy returned while a WithBytes borrow was still open", cfg: fakeConfig(faults{racingDestroyReturnsEarly: true})},
		{name: "capabilities work after a racing Destroy", property: "concurrent use", detail: "after a Destroy racing concurrent operations returned nil, WithBytes called fn", also: []PropertyError{
			{Property: "concurrent use", Detail: "after a Destroy racing concurrent operations returned nil, Size is"},
		}, cfg: fakeConfig(faults{racingDestroyKeepsWorking: true})},
		{name: "Size racing Destroy is neither live nor destroyed", property: "concurrent use", detail: "neither the live size", cfg: fakeConfig(faults{sizeRacesDestroy: true})},
		{name: "Freeze racing Destroy fails", property: "concurrent use", detail: "concurrent operation returned fake: planted failure", cfg: fakeConfig(faults{freezeRacesDestroy: true})},
		{name: "handle of another backend", property: "handle lifecycle", detail: "not the backend under test", cfg: fakeConfig(faults{foreignBackend: true})},
		{name: "byte access lies", property: "ByteAccess", detail: "WithBytes view does not hold the imported material", also: []PropertyError{
			{Property: "ByteAccess", Detail: "EqualTo(altered material)"},
			{Property: "ByteAccess", Detail: "EqualTo(wrong length)"},
			{Property: "concurrent use", Detail: "saw bytes other than the handle's material"},
		}, cfg: fakeConfig(faults{byteAccessLies: true})},
		{name: "view length is not Size", property: "ByteAccess", detail: "WithBytes view length is", also: []PropertyError{
			{Property: "handle lifecycle", Detail: "want imported material size"},
		}, cfg: fakeConfig(faults{sizeLies: true})},
		{name: "WithBytes drops fn's error", property: "ByteAccess", detail: "it returns fn's error", cfg: fakeConfig(faults{withBytesDropsErr: true})},
		{name: "Freeze is a no-op", property: "Freezer", detail: "still writable after Freeze returned nil", cfg: fakeConfig(faults{freezeNoop: true})},
		{name: "Freeze refuses", property: "Freezer", detail: "Freeze of a fresh live handle returned", cfg: fakeConfig(faults{freezeRefuses: true})},
		{name: "Freeze protects only the first page", property: "Freezer", detail: "still writable after Freeze returned nil", cfg: edit(fakeConfig(faults{freezeHeadOnly: true}), func(c *Config) {
			c.Handles[0].ImportSize = 2 * os.Getpagesize()
		})},
		{name: "Freeze destroys", property: "Freezer", detail: "the handle is not alive after Freeze", cfg: fakeConfig(faults{freezeDestroys: true})},
		{name: "Freeze after Destroy succeeds", property: "handle lifecycle", detail: "Freeze returned <nil>, want ErrEnclaveDestroyed", cfg: fakeConfig(faults{freezeAfterDestroy: true})},
		{name: "Derive ignores info", property: "Deriver", detail: "Derive with different info gave the same material", cfg: fakeConfig(faults{deriveIgnoresInfo: true})},
		{name: "Derive is not deterministic", property: "Deriver", detail: "two Derive calls with the same info gave different material", cfg: fakeConfig(faults{deriveRandom: true})},
		{name: "Derive ignores canceled context", property: "Deriver", detail: "already-canceled context returned a handle", also: []PropertyError{
			{Property: "Deriver", Detail: "already-canceled context returned <nil>"},
		}, cfg: fakeConfig(faults{deriveIgnoresCanceled: true})},
		{name: "Derive returns the wrong size", property: "Deriver", detail: "the derived handle's Size is", cfg: fakeConfig(faults{deriveWrongSize: true})},
		{name: "Derive fails", property: "Deriver", detail: "Derive returned enclave: ", cfg: fakeConfig(faults{deriveFails: true})},
		{name: "Derive after Destroy succeeds", property: "handle lifecycle", detail: "Derive returned a handle", also: []PropertyError{
			{Property: "handle lifecycle", Detail: "Derive returned <nil>, want ErrEnclaveDestroyed"},
		}, cfg: fakeConfig(faults{deriveAfterDestroy: true})},
		{name: "Sign with the wrong key", property: "crypto.Signer", detail: "ECDSA SHA-256 signature from Sign does not verify", cfg: fakeConfig(faults{signWrongKey: true})},
		{name: "RSA Sign with the wrong key", property: "crypto.Signer", detail: "RSA PKCS #1 v1.5 SHA-256 signature from Sign does not verify", also: []PropertyError{
			{Property: "crypto.Signer", Detail: "RSA PSS SHA-256 signature from Sign does not verify"},
		}, cfg: fakeConfig(faults{signerKey: "rsa", signWrongKey: true})},
		{name: "Ed25519 Sign with the wrong key", property: "crypto.Signer", detail: "Ed25519 signature from Sign does not verify", cfg: fakeConfig(faults{signerKey: "ed25519", signWrongKey: true})},
		{name: "Sign after Destroy succeeds", property: "handle lifecycle", detail: "Sign returned <nil>, want ErrEnclaveDestroyed", cfg: fakeConfig(faults{signAfterDestroy: true})},
		{name: "Public changes after Destroy", property: "handle lifecycle", detail: "Public changed", cfg: fakeConfig(faults{publicChanges: true})},
		{name: "Decrypt accepts tamper", property: "crypto.Decrypter", detail: "Decrypt accepted a tampered ciphertext", cfg: fakeConfig(faults{decryptAcceptsTamper: true})},
		{name: "Decrypt returns the wrong plaintext", property: "crypto.Decrypter", detail: "did not return the message", cfg: fakeConfig(faults{decryptWrong: true})},
		{name: "Decrypt after Destroy succeeds", property: "handle lifecycle", detail: "Decrypt returned <nil>, want ErrEnclaveDestroyed", cfg: fakeConfig(faults{decryptAfterDestroy: true})},
		{name: "aead accepts tamper", property: "AEAD", detail: "Open of tampered ciphertext", also: []PropertyError{
			{Property: "AEAD", Detail: "Open with different additional data"},
		}, cfg: fakeConfig(faults{aeadAcceptsTamper: true})},
		{name: "Seal ignores dst", property: "AEAD", detail: "Seal did not append to dst", cfg: fakeConfig(faults{aeadIgnoresDst: true})},
		{name: "AEAD accepts any nonce length", property: "AEAD", detail: "Seal with wrong nonce length", also: []PropertyError{
			{Property: "AEAD", Detail: "Open with wrong nonce length"},
		}, cfg: fakeConfig(faults{aeadIgnoresNonceSize: true})},
		{name: "AEAD understates Overhead", property: "AEAD", detail: "more than Overhead", cfg: fakeConfig(faults{aeadBadOverhead: true})},
		{name: "AEAD after Destroy succeeds", property: "handle lifecycle", detail: "Seal returned <nil>, want ErrEnclaveDestroyed", also: []PropertyError{
			{Property: "handle lifecycle", Detail: "Open returned"},
		}, cfg: fakeConfig(faults{aeadAfterDestroy: true})},
		{name: "Attest ignores the nonce", property: "Attester", detail: "evidence for two different nonces is identical", cfg: fakeConfig(faults{attestIgnoresNonce: true})},
		{name: "Attest ignores the nonce with fresh random evidence", property: "Attester", detail: "does not verify against that nonce", cfg: fakeConfig(faults{attestRandom: true})},
		{name: "Attest truncates a long nonce", property: "Attester", detail: "Attest accepted a 65-byte nonce", cfg: fakeConfig(faults{attestTruncates: true})},
		{name: "Attest accepts an empty nonce", property: "Attester", detail: "Attest accepted a 0-byte nonce", cfg: fakeConfig(faults{attestAcceptsEmpty: true})},
		{name: "Attest refuses a 1-byte nonce", property: "Attester", detail: "Attest refused a 1-byte nonce", cfg: fakeConfig(faults{attestRefusesShort: true})},
		{name: "Attest ignores canceled context", property: "Attester", detail: "Attest with an already-canceled context returned", cfg: fakeConfig(faults{attestIgnoresCanceled: true})},
		{name: "Attest returns empty evidence", property: "Attester", detail: "both are required", cfg: fakeConfig(faults{attestEmptyEvidence: true})},
		{name: "Attest after Destroy succeeds", property: "handle lifecycle", detail: "Attest returned <nil>, want ErrEnclaveDestroyed", cfg: fakeConfig(faults{attestAfterDestroy: true})},
		{name: "import does not wipe", property: "Importer", detail: "source on success", also: []PropertyError{
			{Property: "Importer", Detail: "after invalid options"},
			{Property: "Importer", Detail: "after invalid material length"},
			{Property: "Importer", Detail: "after context cancellation"},
		}, cfg: fakeConfig(faults{noWipe: true})},
		{name: "import ignores canceled context", property: "Importer", detail: "already-canceled context returned <nil>", cfg: fakeConfig(faults{importIgnoresCanceled: true})},
		{name: "import accepts bad AES size", property: "Importer", detail: "AES-256-GCM key length returned <nil>", cfg: fakeConfig(faults{acceptBadAESSize: true})},
		{name: "import alters the material", property: "Importer", detail: "does not hold the imported material", cfg: fakeConfig(faults{importAltersMaterial: true})},
		{name: "imported AEAD holds another key", property: "Importer", detail: "it does not hold the imported key", cfg: fakeConfig(faults{aeadWrongKey: true})},
		{name: "imported AES key reports the wrong Overhead", property: "Importer", detail: "an AES-256-GCM handle reports NonceSize", cfg: fakeConfig(faults{aeadBadOverhead: true})},
		{name: "imported material is opaque", property: "Importer", detail: "a PurposeMaterial handle is", cfg: fakeConfig(faults{materialOpaque: true})},
		{name: "refused import returns a live handle", property: "Importer", detail: "a refused import holds no material", cfg: fakeConfig(faults{importRefusalLive: true})},
		{name: "sweeper leaves live", property: "Sweeper", detail: "handle is alive after Sweep(", also: []PropertyError{
			{Property: "Sweeper", Detail: "handle is alive after the borrow ended and Sweep ran"},
		}, cfg: fakeConfig(faults{sweepLeavesLive: true})},
		{name: "Sweep keeps the material of handles it reports dead", property: "Sweeper", detail: "WithBytes returned <nil>, want ErrEnclaveDestroyed", also: []PropertyError{
			{Property: "Sweeper", Detail: "WithBytes called fn"},
			{Property: "Sweeper", Detail: "the handle reads destroyed before the borrow ends"},
		}, cfg: fakeConfig(faults{sweepKeepsMaterial: true})},
		{name: "repeated sweep reports held", property: "Sweeper", detail: "a repeated Sweep", also: []PropertyError{
			{Property: "Sweeper", Detail: "Sweep once the borrow ended"},
		}, cfg: fakeConfig(faults{sweepTwiceHeld: true})},
		{name: "Sweep waits on a held borrow", property: "Sweeper", detail: "it waits for the borrow", cfg: fakeConfig(faults{sweepWaitsOnHeld: true})},
		{name: "Sweep reports an ended context as an error", property: "Sweeper", detail: "a context ending is not an error", cfg: fakeConfig(faults{sweepReportsEnded: true})},
		{name: "confiner unstable", property: "Confiner", detail: "ConfinesProcess changed from", cfg: fakeConfig(faults{unstableConfine: true})},
		{name: "Rank unstable", property: "Prober", detail: "Rank changed from", cfg: fakeConfig(faults{unstableRank: true})},
		{name: "Probe unstable", property: "Prober", detail: "Probe(done) =", cfg: fakeConfig(faults{unstableProbe: true})},
		{name: "panic", property: "panic safety", detail: "fake: ConfinesProcess", cfg: fakeConfig(faults{panicConfine: true})},
		{name: "Probe panics", property: "panic safety", detail: "fake: Probe", cfg: fakeConfig(faults{panicProbe: true})},
		{name: "panic under concurrent use only", property: "panic safety", detail: "fake: WithBytes under concurrent use", cfg: fakeConfig(faults{panicConcurrent: true})},
		{name: "Sweep panics with a borrow open", property: "panic safety", detail: "fake: Sweep with a borrow open", cfg: fakeConfig(faults{panicSweepHeld: true})},
		{name: "WithBytes panics after a Sweep with the borrow open", property: "panic safety", detail: "fake: WithBytes after a Sweep with the borrow open", cfg: fakeConfig(faults{panicSweptBorrow: true})},
		{name: "Name changes", property: "backend identity", detail: "Name changed from", cfg: fakeConfig(faults{unstableName: true})},
		{name: "Backend is nil", property: "handle lifecycle", detail: "Backend returned nil", also: []PropertyError{
			{Property: "handle lifecycle", Detail: "Backend changed"},
			{Property: "Deriver", Detail: "the derived handle's Backend is not its parent's"},
		}, cfg: fakeConfig(faults{backendNil: true})},
		{name: "handle never alive", property: "handle lifecycle", detail: "new handle is not alive", also: []PropertyError{
			{Property: "Deriver", Detail: "the derived handle is not alive"},
		}, cfg: fakeConfig(faults{neverAlive: true})},
		{name: "Size is always 0", property: "handle lifecycle", detail: "new handle size is 0", cfg: fakeConfig(faults{sizeZero: true})},
		{name: "Destroy is always refused", property: "handle lifecycle", detail: "on each of", cfg: fakeConfig(faults{destroyAlwaysRefused: true})},
		{name: "Destroy fails and leaves live", property: "handle lifecycle", detail: "returned fake: planted failure and left the handle alive", cfg: fakeConfig(faults{destroyFails: true})},
		{name: "Derive returns nil and nil", property: "Deriver", detail: "Derive returned a nil handle and a nil error", cfg: fakeConfig(faults{deriveNil: true})},
		{name: "Open ignores dst", property: "AEAD", detail: "Open round trip appended to dst", cfg: fakeConfig(faults{aeadOpenIgnoresDst: true})},
		{name: "Attest refuses the longest nonce", property: "Attester", detail: "Attest refused a 64-byte nonce", cfg: fakeConfig(faults{attestRefusesMax: true})},
		{name: "import accepts a nil option", property: "Importer", detail: "Import with a nil option returned <nil>", cfg: fakeConfig(faults{importAcceptsNil: true})},
		{name: "Sweep alters borrowed material", property: "Sweeper", detail: "the material changed while the borrow was open", cfg: fakeConfig(faults{sweepAltersHeld: true})},
		{name: "Probe fails under a nil context", property: "Prober", detail: "Probe(nil) =", cfg: fakeConfig(faults{probeNilFails: true})},
		{name: "Probe fails under concurrent use", property: "Prober", detail: "a concurrent Probe", cfg: fakeConfig(faults{probeConcurrentFails: true})},
		{name: "Config.New fails", property: "backend identity", detail: "Config.New: fake: planted failure", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.New = func() (enclave.Backend, error) { return nil, errFake }
		})},
		{name: "Config.New returns a typed nil", property: "backend identity", detail: "Config.New returned a nil backend", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.New = func() (enclave.Backend, error) { return (*fakeBackend)(nil), nil }
		})},
		{name: "case New fails", property: "handle lifecycle", detail: "signer.New: fake: planted failure", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles[2].New = func(context.Context, enclave.Backend) (enclave.Handle, error) { return nil, errFake }
		})},
		{name: "case New returns a typed nil", property: "handle lifecycle", detail: "signer.New returned a nil handle", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles[2].New = func(context.Context, enclave.Backend) (enclave.Handle, error) { return (*signerHandle)(nil), nil }
		})},
		{name: "imported case without an Importer", property: "handle lifecycle", detail: "does not provide", cfg: edit(nonPointerConfig(), func(c *Config) {
			c.Handles = []HandleCase{{Name: "material", Import: []enclave.ImportOption{}, ImportSize: materialBytes}}
		})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := runFake(context.Background(), tc.cfg)
			want := append([]PropertyError{{Property: tc.property, Detail: tc.detail}}, tc.also...)
			for _, w := range want {
				if !hasFinding(err, w.Property, w.Detail) {
					t.Errorf("TestBackend did not report property %q with detail %q", w.Property, w.Detail)
				}
			}
			if t.Failed() {
				t.Logf("TestBackend = %v", err)
			}
		})
	}
}

// TestBackendConformance_UncheckedCapabilities proves a declared capability
// the suite cannot exercise is refused, naming it, rather than passed.
func TestBackendConformance_UncheckedCapabilities(t *testing.T) {
	tests := []struct {
		name string
		cap  enclave.Capability
		cfg  Config
	}{
		{name: "unknown handle capability", cap: "teleport", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles[0].Capabilities = append(c.Handles[0].Capabilities, "teleport")
		})},
		{name: "unknown backend capability", cap: "teleport", cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.BackendCapabilities = append(c.BackendCapabilities, "teleport")
		})},
		{name: "Attester without an evidence verifier", cap: enclave.CapabilityAttest, cfg: edit(fakeConfig(faults{attestRandom: true}), func(c *Config) {
			c.VerifyEvidence = nil
		})},
		{name: "Freezer without ByteAccess", cap: enclave.CapabilityFreeze, cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles[1].Capabilities = append(c.Handles[1].Capabilities, enclave.CapabilityFreeze)
		})},
		{name: "Signer with an unknown key type", cap: enclave.CapabilitySign, cfg: fakeConfig(faults{signUnknownKey: true})},
		{name: "Decrypter with a key that is not RSA", cap: enclave.CapabilityDecrypt, cfg: fakeConfig(faults{decryptNotRSA: true})},
		{name: "Deriver with opaque derived handles", cap: enclave.CapabilityDerive, cfg: fakeConfig(faults{deriveOpaque: true})},
		{name: "Deriver with an opaque handle for different info", cap: enclave.CapabilityDerive, cfg: fakeConfig(faults{deriveOpaqueOtherInfo: true})},
		{name: "Importer without an imported case", cap: enclave.CapabilityImport, cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles = c.Handles[2:]
		})},
		{name: "imported AEAD of an algorithm the suite cannot verify", cap: enclave.CapabilityImport, cfg: edit(fakeConfig(faults{}), func(c *Config) {
			c.Handles[1].Import = []enclave.ImportOption{enclave.WithPurpose(enclave.PurposeWrappingKey), enclave.WithAlgorithm("fake-cipher")}
		})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := runFake(context.Background(), tc.cfg)
			if !errors.Is(err, ErrUncheckedCapability) {
				t.Fatalf("TestBackend = %v, want ErrUncheckedCapability", err)
			}
			if !hasUnchecked(err, tc.cap) {
				t.Fatalf("TestBackend did not name capability %q: %v", tc.cap, err)
			}
		})
	}
}

func TestBackendConformance_InvalidConfig(t *testing.T) {
	tests := []struct {
		name string
		fn   func(*Config)
	}{
		{name: "nil New", fn: func(c *Config) { c.New = nil }},
		{name: "no handles", fn: func(c *Config) { c.Handles = nil }},
		{name: "empty case name", fn: func(c *Config) { c.Handles[0].Name = "" }},
		{name: "duplicate case name", fn: func(c *Config) { c.Handles[1].Name = c.Handles[0].Name }},
		{name: "both New and Import", fn: func(c *Config) { c.Handles[2].Import = c.Handles[0].Import }},
		{name: "neither New nor Import", fn: func(c *Config) { c.Handles[2].New = nil }},
		{name: "zero ImportSize", fn: func(c *Config) { c.Handles[0].ImportSize = 0 }},
		{name: "backend capability on a handle", fn: func(c *Config) {
			c.Handles[0].Capabilities = append(c.Handles[0].Capabilities, enclave.CapabilitySweep)
		}},
		{name: "handle capability on the backend", fn: func(c *Config) {
			c.BackendCapabilities = append(c.BackendCapabilities, enclave.CapabilityBytes)
		}},
		{name: "duplicate capability", fn: func(c *Config) {
			c.Handles[0].Capabilities = append(c.Handles[0].Capabilities, enclave.CapabilityBytes)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := runFake(context.Background(), edit(fakeConfig(faults{}), tc.fn))
			var ce *ConfigError
			if !errors.Is(err, ErrInvalidConfig) || !errors.As(err, &ce) {
				t.Fatalf("TestBackend = %v, want a *ConfigError", err)
			}
		})
	}
}

func TestBackendConformance_Aborted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runFake(ctx, fakeConfig(faults{}))
	var ae *AbortedError
	if !errors.As(err, &ae) || !errors.Is(err, ErrAborted) || !errors.Is(err, context.Canceled) {
		t.Fatalf("TestBackend with an ended context = %v, want an *AbortedError caused by context.Canceled", err)
	}
	// A nil context is part of TestBackend's contract.
	if err := runFake(nil, fakeConfig(faults{})); err != nil {
		t.Fatalf("TestBackend with a nil context = %v", err)
	}
}

// A context that ends inside a call the compliant fake then refuses with the
// context's error is an abort, not a finding against the backend.
func TestBackendConformance_AbortedMidCall(t *testing.T) {
	for _, call := range []string{"import", "derive", "attest"} {
		t.Run(call, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := runFake(ctx, fakeConfig(faults{cancelOn: call, cancel: cancel}))
			var fe *FindingsError
			if !errors.As(err, &fe) || len(fe.Findings) != 1 || !errors.Is(fe.Findings[0], ErrAborted) {
				t.Fatalf("TestBackend canceled inside %s = %v, want ErrAborted alone", call, err)
			}
		})
	}
}

// TestBackendConformance_Residue proves the residue check fails a backend that
// keeps a copy, reports a blind or failing sweep as unmeasured rather than
// passed, and notes a skipped one.
func TestBackendConformance_Residue(t *testing.T) {
	if !memscan.Supported {
		// No sweep here: a leaking backend is reported not measured, never
		// passed and never a residue finding.
		err := runFake(context.Background(), residueConfig(faults{residueLeak: true}))
		var nm *NotMeasuredError
		if !errors.As(err, &nm) || nm.Property != "residue" || !errors.Is(err, ErrNotMeasured) || hasProperty(err, "residue") {
			t.Fatalf("TestBackend without a sweep = %v, want a residue NotMeasuredError and no residue finding", err)
		}
		return
	}
	t.Run("leak", func(t *testing.T) {
		if err := runFake(context.Background(), residueConfig(faults{residueLeak: true})); !hasProperty(err, "residue") {
			t.Fatalf("TestBackend did not report the residue: %v", err)
		}
	})
	t.Run("Sweep keeps the material", func(t *testing.T) {
		if err := runFake(context.Background(), residueConfig(faults{sweepKeepsMaterial: true})); !hasProperty(err, "residue") {
			t.Fatalf("TestBackend did not report the residue a Sweep left: %v", err)
		}
	})
	sweeps := []struct {
		name  string
		sweep func([]byte, uintptr) (memscan.Result, error)
	}{
		{name: "blind", sweep: func([]byte, uintptr) (memscan.Result, error) { return memscan.Result{}, nil }},
		{name: "failing", sweep: func([]byte, uintptr) (memscan.Result, error) { return memscan.Result{}, errFake }},
	}
	for _, tc := range sweeps {
		t.Run(tc.name, func(t *testing.T) {
			defer func(orig func([]byte, uintptr) (memscan.Result, error)) { sweepProcess = orig }(sweepProcess)
			sweepProcess = tc.sweep
			if err := runFake(context.Background(), residueConfig(faults{})); !errors.Is(err, ErrNotMeasured) || hasProperty(err, "residue") {
				t.Fatalf("TestBackend with a %s sweep = %v, want ErrNotMeasured and no residue finding", tc.name, err)
			}
		})
	}
	t.Run("sweep fails after its control", func(t *testing.T) {
		defer func(orig func([]byte, uintptr) (memscan.Result, error)) { sweepProcess = orig }(sweepProcess)
		calls := 0
		sweepProcess = func(needle []byte, home uintptr) (memscan.Result, error) {
			if calls++; calls == 1 {
				return memscan.Sweep(needle, home)
			}
			return memscan.Result{}, errFake
		}
		cfg := residueConfig(faults{})
		if err := runFake(context.Background(), cfg); !errors.Is(err, ErrNotMeasured) {
			t.Fatalf("TestBackend = %v, want ErrNotMeasured", err)
		}
	})
	t.Run("short material", func(t *testing.T) {
		cfg := edit(residueConfig(faults{}), func(c *Config) { c.Handles[0].ImportSize = residueNeedleMin - 1 })
		if err := runFake(context.Background(), cfg); !errors.Is(err, ErrNotMeasured) {
			t.Fatalf("TestBackend = %v, want ErrNotMeasured", err)
		}
	})
	t.Run("skipped", func(t *testing.T) {
		notes := 0
		cfg := residueConfig(faults{residueLeak: true})
		cfg.SkipResidueSweep = "accepted for the test"
		cfg.Logf = func(string, ...any) { notes++ }
		if err := runFake(context.Background(), cfg); err != nil || notes == 0 {
			t.Fatalf("TestBackend with the sweep skipped = %v after %d notes, want nil and a note", err, notes)
		}
	})
}

// residueConfig is a swept fake with flt and only its material case, the one
// the sweep measures.
func residueConfig(flt faults) Config {
	cfg := swept(fakeConfig(flt))
	cfg.Handles = cfg.Handles[:1]
	return cfg
}

// TestBackendConformance_UniformMaterialUnmeasured pins that a handle whose
// material is one repeated byte, such as a fresh zeroed region, leaves the
// residue sweep unmeasured: such bytes are everywhere in a process, so a sweep
// that finds them after the end proves nothing about the backend.
func TestBackendConformance_UniformMaterialUnmeasured(t *testing.T) {
	cfg := Config{
		New:                 func() (enclave.Backend, error) { return enclave.DefaultBackend(), nil },
		BackendCapabilities: []enclave.Capability{enclave.CapabilityProbe},
		Handles: []HandleCase{{
			Name: "zeroed",
			New: func(context.Context, enclave.Backend) (enclave.Handle, error) {
				return enclave.NewMemorySized(32)
			},
			Capabilities: []enclave.Capability{enclave.CapabilityBytes, enclave.CapabilityFreeze},
		}},
		Logf: t.Logf,
	}
	err := TestBackend(context.Background(), cfg)
	if !errors.Is(err, ErrNotMeasured) {
		t.Fatalf("TestBackend with zeroed material = %v, want ErrNotMeasured", err)
	}
	var fe *FindingsError
	if errors.As(err, &fe) {
		for _, f := range fe.Findings {
			var pe *PropertyError
			if errors.As(f, &pe) {
				t.Errorf("zeroed material failed a property: %v", pe)
			}
		}
	}
}

// TestBackendConformance_NameRuleIsTheRootPackages holds validBackendName, a
// copy, to the root package's rule, which NewImportSpec applies to the
// algorithm name of a key purpose.
func TestBackendConformance_NameRuleIsTheRootPackages(t *testing.T) {
	tests := []struct {
		name, in string
		want     bool
	}{
		{name: "empty", in: ""},
		{name: "one letter", in: "a", want: true},
		{name: "one digit", in: "7", want: true},
		{name: "inner separators", in: "aes-256.gcm", want: true},
		{name: "64 bytes", in: strings.Repeat("a", 64), want: true},
		{name: "65 bytes", in: strings.Repeat("a", 65)},
		{name: "leading dash", in: "-a"},
		{name: "leading dot", in: ".a"},
		{name: "trailing dash", in: "a-"},
		{name: "trailing dot", in: "a."},
		{name: "separator alone", in: "-"},
		{name: "upper case", in: "aBc"},
		{name: "underscore", in: "a_b"},
		{name: "non-ASCII byte", in: "a\xffb"},
		{name: "non-ASCII letter", in: "a\u00e9b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := enclave.NewImportSpec(enclave.WithPurpose(enclave.PurposeDataKey), enclave.WithAlgorithm(enclave.Algorithm(tc.in)))
			if err != nil && !errors.Is(err, enclave.ErrInvalidImport) {
				t.Fatalf("NewImportSpec(%q) = %v, want nil or ErrInvalidImport", tc.in, err)
			}
			if root := err == nil; root != tc.want {
				t.Errorf("the root package accepts %q: %v, want %v", tc.in, root, tc.want)
			}
			if got := validBackendName(tc.in); got != tc.want {
				t.Errorf("validBackendName(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

// hasProperty reports whether err holds a PropertyError for property.
func hasProperty(err error, property string) bool {
	return hasFinding(err, property, "")
}

// hasFinding reports whether err holds a PropertyError for property whose
// Detail contains detail.
func hasFinding(err error, property, detail string) bool {
	var fe *FindingsError
	if !errors.As(err, &fe) {
		return false
	}
	for _, f := range fe.Findings {
		var pe *PropertyError
		if errors.As(f, &pe) && pe.Property == property && strings.Contains(pe.Detail, detail) {
			return true
		}
	}
	return false
}

// hasUnchecked reports whether err is or holds an UncheckedCapabilityError
// for c.
func hasUnchecked(err error, c enclave.Capability) bool {
	findings := []error{err}
	var fe *FindingsError
	if errors.As(err, &fe) {
		findings = fe.Findings
	}
	for _, f := range findings {
		var ue *UncheckedCapabilityError
		if errors.As(f, &ue) && ue.Capability == c {
			return true
		}
	}
	return false
}
