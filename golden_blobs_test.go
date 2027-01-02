package enclave

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// goldenBlobsDir holds, per release, the blob contract v1 vectors that release
// shipped (scripts/golden-blobs.sh, testdata/golden-blobs/RECORD.md).
const goldenBlobsDir = "testdata/golden-blobs"

// approvedBreaksFile is the list of approved breaks. An entry whose surface is
// sealingEnvelopeSurface names, as its change, a release directory of
// goldenBlobsDir that the current code no longer opens. The gates module
// checks the list's form (build/ci/buildgates/approved_breaks_test.go).
const (
	approvedBreaksFile     = "docs/public-surface-stability/approved-breaks.json"
	sealingEnvelopeSurface = "sealing envelope"
)

// goldenBlobs is what the guard checks: the vectors of every release
// directory, named <release>/<vector>, and the releases an approved break
// names.
type goldenBlobs struct {
	vectors  map[string]contractVector
	releases int
	broken   map[string]bool
}

// loadGoldenBlobs reads the release directories under dir and the list of
// approved breaks. Its checks of the files hold for a release an entry names
// as for any other.
func loadGoldenBlobs(dir, list string) (goldenBlobs, error) {
	var g goldenBlobs
	var err error
	if g.vectors, err = goldenVectors(dir); err != nil {
		return g, fmt.Errorf("loading the golden blobs: %w", err)
	}
	if g.releases, err = checkGoldenReleases(dir, g.vectors); err != nil {
		return g, err
	}
	g.broken, err = approvedBlobBreaks(dir, list)
	return g, err
}

// approvedBlobBreaks returns the releases that the entries of both parts of
// list name. An entry that names no release directory under dir is an error.
// It decodes into maps, because encoding/json matches the fields of a struct
// without regard to case.
func approvedBlobBreaks(dir, list string) (map[string]bool, error) {
	data, err := os.ReadFile(list)
	if err != nil {
		return nil, err
	}
	var parts map[string][]map[string]string
	if err := json.Unmarshal(data, &parts); err != nil {
		return nil, fmt.Errorf("%s: %w", list, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	releases := map[string]bool{}
	for _, e := range entries {
		releases[e.Name()] = e.IsDir()
	}
	broken := map[string]bool{}
	var unknown []error
	for _, part := range []string{"breaks", "released"} {
		for i, entry := range parts[part] {
			if entry["surface"] != sealingEnvelopeSurface {
				continue
			}
			release := entry["change"]
			if !releases[release] {
				unknown = append(unknown, fmt.Errorf("%s: %s[%d] names %q, which is no release directory of %s", list, part, i, release, dir))
				continue
			}
			broken[release] = true
		}
	}
	return broken, errors.Join(unknown...)
}

// check opens the vector called name with open. The vector of a release that
// an approved break names must be intact and refused; any other must open.
func (g goldenBlobs) check(name string, open func(contractVector) error) error {
	v := g.vectors[name]
	release, _, _ := strings.Cut(name, "/")
	if !g.broken[release] {
		if err := open(v); err != nil {
			return fmt.Errorf("the current code does not open %s: %w", name, err)
		}
		return nil
	}
	if err := intactGoldenVector(v); err != nil {
		return fmt.Errorf("%s is damaged, which no approved break accepts: %w", name, err)
	}
	err := open(v)
	if err == nil {
		return fmt.Errorf("an approved break names %s, but the current code opens %s", release, name)
	}
	if !isGoldenRefusal(err) {
		return fmt.Errorf("an approved break names %s, but the current code does not refuse %s: %w", release, name, err)
	}
	return nil
}

// isGoldenRefusal reports whether err is the package refusing a sealed value.
// A plaintext that differs is none, and neither is a failure that says nothing
// about the value, such as locked memory running out.
func isGoldenRefusal(err error) bool {
	return slices.ContainsFunc([]error{
		ErrSealedAuthentication, ErrUnknownSealedVersion, ErrUnsupportedAlgorithm, ErrAlgorithmUnavailable,
	}, func(refusal error) bool { return errors.Is(err, refusal) })
}

// intactGoldenVector opens v with the reference decoder, which depends on none
// of the package's code, and returns what differs from the documented form. It
// tells a vector the current code refuses from one that is damaged.
func intactGoldenVector(v contractVector) error {
	var r contractRef
	switch v.EnvelopeVersion {
	case refEnvelopeV1, refEnvelopeV2, refEnvelopeV3:
	default:
		return fmt.Errorf("envelope version %d is not in the contract", v.EnvelopeVersion)
	}
	unwrap := func(what string, wrapping, blob []byte, kind byte, gen uint32, want []byte) error {
		header := binary.BigEndian.AppendUint32([]byte{refBlobVersion, kind}, gen)
		if !bytes.HasPrefix(blob, header) {
			return fmt.Errorf("%s does not lead with its header", what)
		}
		key, err := r.open(wrapping, blob[refHeaderLen:], header)
		if err != nil {
			return fmt.Errorf("%s: %w", what, err)
		}
		if !bytes.Equal(key, want) {
			return fmt.Errorf("%s holds another key", what)
		}
		return nil
	}
	if v.KEK == nil {
		if err := unwrap("blob", r.derive(v), v.Blob, refKindProvider, 0, v.DEK); err != nil {
			return err
		}
	} else {
		if err := unwrap("kek_blob", r.derive(v), v.KEKBlob, refKindKEK, v.KEKGeneration, v.KEK); err != nil {
			return err
		}
		if err := unwrap("blob", v.KEK, v.Blob, refKindDEK, v.KEKGeneration, v.DEK); err != nil {
			return err
		}
	}
	if !bytes.Equal(v.AAD, r.aad(v)) {
		return errors.New("aad is not the documented AAD")
	}
	plaintext, err := r.open(v.DEK, v.Sealed, v.AAD)
	if err != nil {
		return fmt.Errorf("sealed: %w", err)
	}
	if !bytes.Equal(plaintext, v.Plaintext) {
		return errors.New("sealed holds another plaintext")
	}
	return nil
}

// goldenVectors returns every vector in the release directories under dir,
// named <release>/<vector>. It refuses a release that gives two vectors one
// name, since the map would hold only the second.
func goldenVectors(dir string) (map[string]contractVector, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]contractVector{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		for _, name := range []string{rootKeyFile, softwareFile} {
			data, err := os.ReadFile(filepath.Join(dir, e.Name(), name))
			if err != nil {
				return nil, err
			}
			var f contractFile
			if err := json.Unmarshal(data, &f); err != nil {
				return nil, fmt.Errorf("%s/%s: %w", e.Name(), name, err)
			}
			if len(f.Vectors) == 0 {
				return nil, fmt.Errorf("%s/%s holds no vectors", e.Name(), name)
			}
			for _, v := range f.Vectors {
				key := e.Name() + "/" + v.Name
				if _, ok := out[key]; ok {
					return nil, fmt.Errorf("%s/%s: %s already holds a vector named %q", e.Name(), name, e.Name(), v.Name)
				}
				v.DerivedKey = contractRef{}.derive(v)
				out[key] = v
			}
		}
	}
	return out, nil
}

// openGoldenVector opens v with the current code, through the path its mode
// takes, and returns what refused or differed.
func openGoldenVector(t *testing.T, v contractVector) error {
	t.Helper()
	ctx := t.Context()
	switch v.EnvelopeVersion {
	case sealedVersionV1, sealedVersionV2, sealedVersionV3:
	default:
		return fmt.Errorf("envelope version %d is not one of blob contract v%d", v.EnvelopeVersion, blobContractVersion)
	}
	params := vectorParameters(v)
	dek, err := newMemorySized(refKeyLen)
	if err != nil {
		return err
	}
	defer func() { _ = dek.Destroy() }()

	if v.KEK != nil {
		wrapping := bytes.Clone(v.RootKey)
		if err := deriveWrappingKeyWith(params.KEKDerivation, wrapping, bytes.Clone(v.WrappingSalt)); err != nil {
			return fmt.Errorf("deriveWrappingKeyWith: %w", err)
		}
		root, err := newMemory(wrapping)
		if err != nil {
			return err
		}
		defer func() { _ = root.Destroy() }()
		kek, err := newMemory(bytes.Clone(v.KEK))
		if err != nil {
			return err
		}
		defer func() { _ = kek.Destroy() }()
		gen := v.KEKGeneration
		s := &sealerState{
			mode: ModeRootKey, params: params, root: root, kek: kek, kekGen: gen,
			kekBlobs: map[uint32][]byte{gen: bytes.Clone(v.KEKBlob)},
			kekRefs:  map[uint32]*atomic.Int64{gen: new(atomic.Int64)},
		}
		s.unprotect = s.unprotectRootKey
		if err := s.unprotectRootKey(ctx, bytes.Clone(v.Blob), dek); err != nil {
			return fmt.Errorf("unprotectRootKey: %w", err)
		}
		if err := openGoldenSealed(v, dek); err != nil {
			return err
		}
		return openGoldenEnvelope(ctx, v, &envelopeSealer{sealerState: s})
	}

	// The provider has derived its Protect key, as its first Protect would.
	// Another key than the vector's is the blob's refusal, not a failure here.
	root, err := newMemory(bytes.Clone(v.RootKey))
	if err != nil {
		return err
	}
	p := &softwareProvider{s: &softwareState{root: root}}
	defer func() { _ = p.Destroy() }()
	p.s.mu.Lock()
	_, err = p.s.protectKeyLocked()
	p.s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("protectKeyLocked: %w", err)
	}
	raw := make([]byte, refKeyLen)
	defer clear(raw)
	if err := p.Unprotect(ctx, bytes.Clone(v.Blob), raw); err != nil {
		return fmt.Errorf("Unprotect: %w", err)
	}
	if err := dek.WithBytes(func(b []byte) error { copy(b, raw); return nil }); err != nil {
		return err
	}
	if err := openGoldenSealed(v, dek); err != nil {
		return err
	}

	sealer, err := NewSealer(WithKeyProtector(p))
	if err != nil {
		return fmt.Errorf("NewSealer: %w", err)
	}
	defer func() { _ = sealer.Destroy() }()
	e, err := envelopeOf(sealer)
	if err != nil {
		return fmt.Errorf("envelopeOf: %w", err)
	}
	return openGoldenEnvelope(ctx, v, e)
}

// openGoldenEnvelope opens v's whole envelope through a Sealed's Open, under
// sealer, and compares it.
func openGoldenEnvelope(ctx context.Context, v contractVector, sealer *envelopeSealer) error {
	sv := &sealedValue{sealedState: &sealedState{
		sealer: sealer, sealed: bytes.Clone(v.Sealed), blob: bytes.Clone(v.Blob),
		size: len(v.Plaintext), version: v.EnvelopeVersion, params: vectorParameters(v), sealedAtGen: sweepGeneration(),
	}}
	opened, err := sv.Open(ctx)
	if err != nil {
		return fmt.Errorf("Open: %w", err)
	}
	defer func() { _ = opened.Destroy() }()
	if !holds(opened, v.Plaintext) {
		return errors.New("Open did not return the plaintext")
	}
	return nil
}

// openGoldenSealed opens the sealed value under dek and compares it.
func openGoldenSealed(v contractVector, dek *lockedRegion) error {
	aad, err := envelopeAAD(v.EnvelopeVersion, vectorParameters(v), v.Blob)
	if err != nil {
		return fmt.Errorf("envelopeAAD: %w", err)
	}
	out := make([]byte, len(v.Plaintext))
	defer clear(out)
	if err := openWithKeyInto(dek, bytes.Clone(v.Sealed), aad, out); err != nil {
		return fmt.Errorf("openWithKeyInto: %w", err)
	}
	if !bytes.Equal(out, v.Plaintext) {
		return errors.New("opened to another plaintext")
	}
	return nil
}

// goldenVectorsPerRelease is how many vectors each release holds at least:
// root-key and software-provider envelopes, each at envelope versions 1 and 2.
const goldenVectorsPerRelease = 4

// checkGoldenReleases counts vectors, which goldenVectors read from dir, for
// each release directory under dir. It returns the number of releases, and an
// error that names every release with fewer than goldenVectorsPerRelease.
func checkGoldenReleases(dir string, vectors map[string]contractVector) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	releases := 0
	var short []error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		releases++
		held := 0
		for name := range vectors {
			if strings.HasPrefix(name, e.Name()+"/") {
				held++
			}
		}
		if held < goldenVectorsPerRelease {
			short = append(short, fmt.Errorf("release %s holds %d vector(s); want at least %d", e.Name(), held, goldenVectorsPerRelease))
		}
	}
	if releases == 0 {
		return 0, fmt.Errorf("%s holds no release", dir)
	}
	return releases, errors.Join(short...)
}

// TestGoldenBlobs_Open is the golden sealed-blob guard: the current code opens
// every sealed value recorded under goldenBlobsDir to its plaintext, and every
// release there holds at least goldenVectorsPerRelease of them. The one
// exception is a release an entry of approvedBreaksFile names: the current code
// must refuse each of its vectors. The test does not depend on SURFACE_FREEZE:
// the freeze setting governs only the exported-API diff gate.
func TestGoldenBlobs_Open(t *testing.T) {
	g, err := loadGoldenBlobs(goldenBlobsDir, approvedBreaksFile)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for name := range g.vectors {
		t.Run(name, func(t *testing.T) {
			if err := g.check(name, func(v contractVector) error { return openGoldenVector(t, v) }); err != nil {
				t.Fatal(err)
			}
			checked++
		})
	}
	if checked != len(g.vectors) {
		t.Errorf("%d of %d golden blobs passed", checked, len(g.vectors))
	}
	t.Logf("%d of %d golden blobs passed across %d release(s), %d of them under an approved break",
		checked, len(g.vectors), g.releases, len(g.broken))
}

// recordGoldenRelease writes the release directory of dir that holds the given
// vectors.
func recordGoldenRelease(t *testing.T, dir, release string, software, rootKey []contractVector) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, release), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, vectors := range map[string][]contractVector{softwareFile: software, rootKeyFile: rootKey} {
		data := marshalContract(t, contractFile{Vectors: vectors})
		if err := os.WriteFile(filepath.Join(dir, release, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// TestGoldenBlobs_MinimumPerRelease shows the minimum holds for each release
// on its own: the vectors one release has to spare do not make up for those
// another lost, and neither does a vector name given twice.
func TestGoldenBlobs_MinimumPerRelease(t *testing.T) {
	var software, rootKey contractFile
	readContractFile(t, softwareFile, &software)
	readContractFile(t, rootKeyFile, &rootKey)
	if len(software.Vectors) < 2 || len(rootKey.Vectors) < 3 {
		t.Fatalf("%s holds %d software-provider and %d root-key vectors; want at least 2 and 3",
			contractV1Dir, len(software.Vectors), len(rootKey.Vectors))
	}
	const first, second = "v0.0.1", "v0.0.2"

	t.Run("4 and 4", func(t *testing.T) {
		dir := t.TempDir()
		recordGoldenRelease(t, dir, first, software.Vectors[:2], rootKey.Vectors[:2])
		recordGoldenRelease(t, dir, second, software.Vectors[:2], rootKey.Vectors[:2])
		vectors, err := goldenVectors(dir)
		if err != nil {
			t.Fatal(err)
		}
		if releases, err := checkGoldenReleases(dir, vectors); err != nil || releases != 2 {
			t.Errorf("checkGoldenReleases = %d, %v; want 2 releases and no error", releases, err)
		}
	})
	t.Run("3 and 5", func(t *testing.T) {
		dir := t.TempDir()
		recordGoldenRelease(t, dir, first, software.Vectors[:2], rootKey.Vectors[:1])
		recordGoldenRelease(t, dir, second, software.Vectors[:2], rootKey.Vectors[:3])
		vectors, err := goldenVectors(dir)
		if err != nil {
			t.Fatal(err)
		}
		_, err = checkGoldenReleases(dir, vectors)
		if err == nil {
			t.Fatalf("a release with 3 vectors passed beside one with 5; want an error that names %s", first)
		}
		if msg := err.Error(); !strings.Contains(msg, first+" holds 3 ") || strings.Contains(msg, second) {
			t.Errorf("error %q; want it to name %s with 3 vectors, and not %s", msg, first, second)
		}
	})
	t.Run("one name twice", func(t *testing.T) {
		dir := t.TempDir()
		twice := append(rootKey.Vectors[:2:2], rootKey.Vectors[1])
		recordGoldenRelease(t, dir, first, software.Vectors[:2], twice)
		if _, err := goldenVectors(dir); err == nil || !strings.Contains(err.Error(), rootKey.Vectors[1].Name) {
			t.Errorf("goldenVectors = %v; want an error that names %q", err, rootKey.Vectors[1].Name)
		}
	})
	t.Run("no release", func(t *testing.T) {
		if _, err := checkGoldenReleases(t.TempDir(), nil); err == nil {
			t.Error("a directory with no release passed")
		}
	})
}

// The two throwaway releases the approved-break tests record.
const brokenRelease, intactRelease = "v0.0.1", "v0.0.2"

// throwawayReleases records brokenRelease and intactRelease, each with the
// vectors of testdata/contract-v1, in a temporary directory.
func throwawayReleases(t *testing.T) string {
	t.Helper()
	var software, rootKey contractFile
	readContractFile(t, softwareFile, &software)
	readContractFile(t, rootKeyFile, &rootKey)
	dir := t.TempDir()
	for _, release := range []string{brokenRelease, intactRelease} {
		recordGoldenRelease(t, dir, release, software.Vectors, rootKey.Vectors)
	}
	return dir
}

// writeBreaks writes a list whose given part holds one entry.
func writeBreaks(t *testing.T, part, surface, change string) string {
	t.Helper()
	parts := map[string][]map[string]string{"breaks": {}, "released": {}}
	parts[part] = append(parts[part], map[string]string{
		"surface": surface, "change": change, "release": "v1.0.1", "reason": "r", "replacement": "p", "approval": "a",
	})
	data, err := json.Marshal(parts)
	if err != nil {
		t.Fatal(err)
	}
	return writeList(t, data)
}

func writeList(t *testing.T, data []byte) string {
	t.Helper()
	list := filepath.Join(t.TempDir(), "approved-breaks.json")
	if err := os.WriteFile(list, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return list
}

// goldenFailures runs the guard over dir with list and returns the failure of
// each vector that has one. change stands in for a change of the package: it
// alters what the package is given to open, and leaves the vector files alone.
func goldenFailures(t *testing.T, dir, list string, change func(name string, v *contractVector)) map[string]error {
	t.Helper()
	g, err := loadGoldenBlobs(dir, list)
	if err != nil {
		t.Fatal(err)
	}
	failures := map[string]error{}
	for name := range g.vectors {
		if err := g.check(name, func(v contractVector) error {
			change(name, &v)
			return openGoldenVector(t, v)
		}); err != nil {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("the failure of %s does not name it: %v", name, err)
			}
			failures[name] = err
		}
	}
	return failures
}

// unchanged is the package as it is.
func unchanged(string, *contractVector) {}

// refusesBroken is a package that no longer opens the blobs of brokenRelease.
func refusesBroken(name string, v *contractVector) {
	if strings.HasPrefix(name, brokenRelease+"/") {
		v.Sealed = bytes.Clone(v.Sealed)
		v.Sealed[len(v.Sealed)-1] ^= 1
	}
}

// wantBrokenReleaseFails requires a failure of every vector of brokenRelease
// and of no other.
func wantBrokenReleaseFails(t *testing.T, dir string, failures map[string]error) {
	t.Helper()
	vectors, err := goldenVectors(dir)
	if err != nil {
		t.Fatal(err)
	}
	for name := range vectors {
		if want := strings.HasPrefix(name, brokenRelease+"/"); (failures[name] != nil) != want {
			t.Errorf("%s: failure %v; want one: %v", name, failures[name], want)
		}
	}
}

// TestGoldenBlobs_ApprovedBreakIsRefused shows that a release whose blobs no
// longer open fails, and passes with the entry that names it in either part of
// the list.
func TestGoldenBlobs_ApprovedBreakIsRefused(t *testing.T) {
	dir := throwawayReleases(t)
	for name, list := range map[string]string{
		"no entry":        writeList(t, []byte(`{"breaks":[],"released":[]}`)),
		"another surface": writeBreaks(t, "breaks", "example.com/surface", brokenRelease),
	} {
		t.Run(name, func(t *testing.T) {
			wantBrokenReleaseFails(t, dir, goldenFailures(t, dir, list, refusesBroken))
		})
	}
	for _, part := range []string{"breaks", "released"} {
		t.Run(part, func(t *testing.T) {
			list := writeBreaks(t, part, sealingEnvelopeSurface, brokenRelease)
			if failures := goldenFailures(t, dir, list, refusesBroken); len(failures) > 0 {
				t.Errorf("an approved break failed: %v", failures)
			}
		})
	}
}

// TestGoldenBlobs_EntryForABlobThatOpensFails shows that an entry passes only
// when every vector of its release is refused: one that opens, to its own
// plaintext or to another, fails, and so does a failure that is no refusal.
func TestGoldenBlobs_EntryForABlobThatOpensFails(t *testing.T) {
	dir := throwawayReleases(t)
	list := writeBreaks(t, "breaks", sealingEnvelopeSurface, brokenRelease)

	t.Run("every vector opens", func(t *testing.T) {
		wantBrokenReleaseFails(t, dir, goldenFailures(t, dir, list, unchanged))
	})
	for _, opens := range []string{
		brokenRelease + "/software-provider-envelope-v2", brokenRelease + "/root-key-envelope-v1",
	} {
		t.Run("one vector opens", func(t *testing.T) {
			failures := goldenFailures(t, dir, list, func(name string, v *contractVector) {
				if name != opens {
					refusesBroken(name, v)
				}
			})
			if len(failures) != 1 || failures[opens] == nil {
				t.Errorf("failures %v; want one, of %s", failures, opens)
			}
		})
	}
	t.Run("other bytes", func(t *testing.T) {
		wantBrokenReleaseFails(t, dir, goldenFailures(t, dir, list, func(name string, v *contractVector) {
			if strings.HasPrefix(name, brokenRelease+"/") {
				v.Plaintext = bytes.Clone(v.Plaintext)
				v.Plaintext[0] ^= 1
			}
		}))
	})
	t.Run("no refusal", func(t *testing.T) {
		g, err := loadGoldenBlobs(dir, list)
		if err != nil {
			t.Fatal(err)
		}
		name := brokenRelease + "/root-key-envelope-v2"
		err = g.check(name, func(contractVector) error { return ErrLockedMemoryUnavailable })
		if !errors.Is(err, ErrLockedMemoryUnavailable) {
			t.Errorf("check = %v; want the failure that refused nothing", err)
		}
	})
}

// TestGoldenBlobs_EntryForAnUnknownReleaseFails shows that an entry has to name
// a release directory exactly, in either part of the list.
func TestGoldenBlobs_EntryForAnUnknownReleaseFails(t *testing.T) {
	dir := throwawayReleases(t)
	if err := os.WriteFile(filepath.Join(dir, "RECORD.md"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"breaks", "released"} {
		for _, change := range []string{"v9.9.9", "RECORD.md", "", brokenRelease + "/", "./" + brokenRelease} {
			list := writeBreaks(t, part, sealingEnvelopeSurface, change)
			if _, err := loadGoldenBlobs(dir, list); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", change)) {
				t.Errorf("%s: an entry for %q: %v; want an error that names it", part, change, err)
			}
		}
	}
}

// TestGoldenBlobs_EntryHidesNoDamagedVector shows that damaged test data fails
// under an entry as it does without one.
func TestGoldenBlobs_EntryHidesNoDamagedVector(t *testing.T) {
	list := writeBreaks(t, "breaks", sealingEnvelopeSurface, brokenRelease)
	flip := func(b *hexBytes) {
		*b = bytes.Clone(*b)
		(*b)[len(*b)-1] ^= 1
	}
	const rootKey, software = brokenRelease + "/root-key-envelope-v2", brokenRelease + "/software-provider-envelope-v2"
	for what, c := range map[string]struct {
		vector string
		damage func(*contractVector)
	}{
		"root key":            {rootKey, func(v *contractVector) { flip(&v.RootKey) }},
		"kek_blob":            {rootKey, func(v *contractVector) { flip(&v.KEKBlob) }},
		"kek_blob cut":        {rootKey, func(v *contractVector) { v.KEKBlob = v.KEKBlob[:5] }},
		"root-key blob":       {rootKey, func(v *contractVector) { flip(&v.Blob) }},
		"kek generation":      {rootKey, func(v *contractVector) { v.KEKGeneration++ }},
		"provider blob":       {software, func(v *contractVector) { flip(&v.Blob) }},
		"provider blob empty": {software, func(v *contractVector) { v.Blob = nil }},
		"dek":                 {software, func(v *contractVector) { flip(&v.DEK) }},
		"aad":                 {software, func(v *contractVector) { flip(&v.AAD) }},
		"sealed":              {software, func(v *contractVector) { flip(&v.Sealed) }},
		"sealed empty":        {software, func(v *contractVector) { v.Sealed = nil }},
		"plaintext":           {software, func(v *contractVector) { flip(&v.Plaintext) }},
		"envelope version":    {software, func(v *contractVector) { v.EnvelopeVersion = 9 }},
	} {
		t.Run(what, func(t *testing.T) {
			g, err := loadGoldenBlobs(throwawayReleases(t), list)
			if err != nil {
				t.Fatal(err)
			}
			refuse := func(contractVector) error { return ErrSealedAuthentication }
			if err := g.check(c.vector, refuse); err != nil {
				t.Fatalf("before the damage: %v", err)
			}
			v := g.vectors[c.vector]
			c.damage(&v)
			v.DerivedKey = contractRef{}.derive(v)
			g.vectors[c.vector] = v
			if err := g.check(c.vector, refuse); err == nil || !strings.Contains(err.Error(), c.vector) {
				t.Errorf("check = %v; want an error that names %s", err, c.vector)
			}
		})
	}

	for what, data := range map[string][]byte{
		"missing": nil, "malformed": []byte(`{`), "empty": []byte(`{"vectors":[]}`),
	} {
		t.Run("file "+what, func(t *testing.T) {
			dir := throwawayReleases(t)
			writeOrRemove(t, filepath.Join(dir, brokenRelease, rootKeyFile), data)
			if _, err := loadGoldenBlobs(dir, list); err == nil {
				t.Errorf("a vector file that is %s loaded under an entry", what)
			}
		})
	}
	t.Run("below the minimum", func(t *testing.T) {
		dir := throwawayReleases(t)
		vectors, err := goldenVectors(dir)
		if err != nil {
			t.Fatal(err)
		}
		recordGoldenRelease(t, dir, brokenRelease, []contractVector{vectors[software]}, []contractVector{vectors[rootKey]})
		if _, err := loadGoldenBlobs(dir, list); err == nil || !strings.Contains(err.Error(), brokenRelease+" holds 2 ") {
			t.Errorf("loadGoldenBlobs = %v; want an error that names %s with 2 vectors", err, brokenRelease)
		}
	})
}

// writeOrRemove puts data in file, or removes it when data is nil.
func writeOrRemove(t *testing.T, file string, data []byte) {
	t.Helper()
	err := os.Remove(file)
	if data != nil {
		err = os.WriteFile(file, data, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
}

// TestGoldenBlobs_UnreadableListFails shows that the guard needs the list.
func TestGoldenBlobs_UnreadableListFails(t *testing.T) {
	dir := throwawayReleases(t)
	for what, list := range map[string]string{
		"missing":   filepath.Join(t.TempDir(), "absent.json"),
		"empty":     writeList(t, nil),
		"malformed": writeList(t, []byte(`{"breaks":[`)),
	} {
		if _, err := loadGoldenBlobs(dir, list); err == nil {
			t.Errorf("a list that is %s was read", what)
		}
	}
}

// TestGoldenBlobs_TamperedBlob shows the guard catches a sealed value that does
// not authenticate and an envelope version the current code does not know.
func TestGoldenBlobs_TamperedBlob(t *testing.T) {
	vectors, err := goldenVectors(goldenBlobsDir)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range vectors {
		t.Run(name, func(t *testing.T) {
			v.Sealed = bytes.Clone(v.Sealed)
			v.Sealed[len(v.Sealed)-1] ^= 1
			if err := openGoldenVector(t, v); err == nil {
				t.Fatal("a tampered sealed value opened")
			}
		})
	}
	for name, v := range vectors {
		v.EnvelopeVersion = 9
		if err := openGoldenVector(t, v); err == nil {
			t.Errorf("%s: an envelope version outside the contract opened", name)
		}
		break
	}
}

// TestGoldenBlobs_OpensVersion3Vectors shows the golden reader opens the
// version 3 vectors of testdata/contract-v1, so a release that ships them can
// be recorded.
func TestGoldenBlobs_OpensVersion3Vectors(t *testing.T) {
	vectors, _ := loadContractVectors(t)
	want := map[string]bool{
		"software-provider-envelope-v3":    true,
		"root-key-envelope-v3-hkdf-sha256": true,
		"root-key-envelope-v3-hkdf-sha384": true,
		"root-key-envelope-v3-hkdf-sha512": true,
	}
	for name := range want {
		if v, ok := vectors[name]; !ok || v.EnvelopeVersion != sealedVersionV3 {
			t.Errorf("%s holds no version 3 vector %q", contractV1Dir, name)
		}
	}
	for name, v := range vectors {
		if v.EnvelopeVersion != sealedVersionV3 {
			continue
		}
		t.Run(name, func(t *testing.T) {
			if !want[name] {
				t.Error("a version 3 vector this test does not name")
			}
			if err := openGoldenVector(t, v); err != nil {
				t.Fatalf("the current code does not open it: %v", err)
			}
			v.Sealed = bytes.Clone(v.Sealed)
			v.Sealed[len(v.Sealed)-1] ^= 1
			if err := openGoldenVector(t, v); err == nil {
				t.Error("a tampered sealed value opened")
			}
		})
	}
}

func TestGoldenBlobs_Missing(t *testing.T) {
	if _, err := goldenVectors(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Error("an absent directory loaded")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "v0.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := goldenVectors(dir); err == nil {
		t.Error("a release directory with no vectors loaded")
	}
	for _, f := range []string{rootKeyFile, softwareFile} {
		if err := os.WriteFile(filepath.Join(dir, "v0.0.0", f), []byte(`{"vectors":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := goldenVectors(dir); err == nil {
		t.Error("an empty vector file loaded")
	}
	if err := os.WriteFile(filepath.Join(dir, "v0.0.0", rootKeyFile), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := goldenVectors(dir); err == nil {
		t.Error("a malformed vector file loaded")
	}
}
