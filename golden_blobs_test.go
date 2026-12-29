package enclave

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// goldenBlobsDir holds, per release, the blob contract v1 vectors that release
// shipped (scripts/golden-blobs.sh, testdata/golden-blobs/RECORD.md).
const goldenBlobsDir = "testdata/golden-blobs"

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
		if err := s.unprotectRootKey(ctx, bytes.Clone(v.Blob), dek); err != nil {
			return fmt.Errorf("unprotectRootKey: %w", err)
		}
		return openGoldenSealed(v, dek)
	}

	p := softwareProviderFor(t, v)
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

	// The whole envelope, through a Sealer's Open.
	sealer, err := NewSealer(WithKeyProtector(p))
	if err != nil {
		return fmt.Errorf("NewSealer: %w", err)
	}
	defer func() { _ = sealer.Destroy() }()
	e, err := envelopeOf(sealer)
	if err != nil {
		return fmt.Errorf("envelopeOf: %w", err)
	}
	sv := &sealedValue{sealedState: &sealedState{
		sealer: e, sealed: bytes.Clone(v.Sealed), blob: bytes.Clone(v.Blob),
		size: len(v.Plaintext), version: v.EnvelopeVersion, params: params, sealedAtGen: sweepGeneration(),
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
// release there holds at least goldenVectorsPerRelease of them. A blob it
// cannot open fails the test whatever SURFACE_FREEZE says: the freeze setting
// governs only the exported-API diff gate.
func TestGoldenBlobs_Open(t *testing.T) {
	vectors, err := goldenVectors(goldenBlobsDir)
	if err != nil {
		t.Fatalf("loading the golden blobs: %v", err)
	}
	releases, err := checkGoldenReleases(goldenBlobsDir, vectors)
	if err != nil {
		t.Fatal(err)
	}
	opened := 0
	for name, v := range vectors {
		t.Run(name, func(t *testing.T) {
			if err := openGoldenVector(t, v); err != nil {
				t.Fatalf("the current code does not open %s: %v", name, err)
			}
			opened++
		})
	}
	if opened != len(vectors) {
		t.Errorf("opened %d of %d golden blobs", opened, len(vectors))
	}
	t.Logf("opened %d of %d golden blobs across %d release(s)", opened, len(vectors), releases)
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
	record := func(t *testing.T, dir, release string, software, rootKey []contractVector) {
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
	const first, second = "v0.0.1", "v0.0.2"

	t.Run("4 and 4", func(t *testing.T) {
		dir := t.TempDir()
		record(t, dir, first, software.Vectors[:2], rootKey.Vectors[:2])
		record(t, dir, second, software.Vectors[:2], rootKey.Vectors[:2])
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
		record(t, dir, first, software.Vectors[:2], rootKey.Vectors[:1])
		record(t, dir, second, software.Vectors[:2], rootKey.Vectors[:3])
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
		record(t, dir, first, software.Vectors[:2], twice)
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
