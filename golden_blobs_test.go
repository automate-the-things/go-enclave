package enclave

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

// goldenBlobsDir holds, per release, the blob contract v1 vectors that release
// shipped (scripts/golden-blobs.sh, testdata/golden-blobs/RECORD.md).
const goldenBlobsDir = "testdata/golden-blobs"

// surfaceFreezeEnv is the freeze setting the Makefile exports: empty or "0"
// before the version 1 release-candidate freeze, "1" from it.
const surfaceFreezeEnv = "SURFACE_FREEZE"

// surfaceFrozen parses the freeze setting. Any value but "", "0" and "1" is
// refused, so a typo cannot disarm the guard.
func surfaceFrozen(v string) (bool, error) {
	switch v {
	case "", "0":
		return false, nil
	case "1":
		return true, nil
	}
	return false, fmt.Errorf("%s=%q: want empty, 0 or 1", surfaceFreezeEnv, v)
}

// reportSurface records an incompatible change: an error when frozen, a log
// line otherwise.
func reportSurface(t testing.TB, frozen bool, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	if frozen {
		t.Errorf("public surface: %s", msg)
		return
	}
	t.Logf("public surface (%s unset, reported only): %s", surfaceFreezeEnv, msg)
}

// goldenVectors returns every vector under goldenBlobsDir, named
// <release>/<vector>.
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
				out[e.Name()+"/"+v.Name] = v
			}
		}
	}
	return out, nil
}

// openGoldenVector opens v with the current code, through the path its mode
// takes, and returns what refused or differed.
func openGoldenVector(ctx context.Context, v contractVector) error {
	switch v.EnvelopeVersion {
	case sealedVersionV1, sealedVersionV2:
	default:
		return fmt.Errorf("envelope version %d is not one of blob contract v%d", v.EnvelopeVersion, blobContractVersion)
	}
	dek, err := newMemorySized(refKeyLen)
	if err != nil {
		return err
	}
	defer func() { _ = dek.Destroy() }()

	if v.KEK != nil {
		wrapping := bytes.Clone(v.RootKey)
		if err := deriveWrappingKey(wrapping, bytes.Clone(v.WrappingSalt)); err != nil {
			return fmt.Errorf("deriveWrappingKey: %w", err)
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
			mode: ModeRootKey, root: root, kek: kek, kekGen: gen,
			kekBlobs: map[uint32][]byte{gen: bytes.Clone(v.KEKBlob)},
			kekRefs:  map[uint32]*atomic.Int64{gen: new(atomic.Int64)},
		}
		if err := s.unprotectRootKey(ctx, bytes.Clone(v.Blob), dek); err != nil {
			return fmt.Errorf("unprotectRootKey: %w", err)
		}
		return openGoldenSealed(v, dek)
	}

	rootKey, err := newMemory(bytes.Clone(v.RootKey))
	if err != nil {
		return err
	}
	p := &softwareProvider{s: &softwareState{root: rootKey}}
	defer func() { _ = p.Destroy() }()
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
		size: len(v.Plaintext), version: v.EnvelopeVersion, sealedAtGen: sweepGeneration(),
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
	aad, err := sealedAAD(v.EnvelopeVersion, v.Blob)
	if err != nil {
		return fmt.Errorf("sealedAAD: %w", err)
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

// TestGoldenBlobs_Open is the golden sealed-blob guard: the current code opens
// every sealed value an earlier release produced to its plaintext.
func TestGoldenBlobs_Open(t *testing.T) {
	frozen, err := surfaceFrozen(os.Getenv(surfaceFreezeEnv))
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := goldenVectors(goldenBlobsDir)
	if err != nil {
		t.Fatalf("loading the golden blobs: %v", err)
	}
	if len(vectors) == 0 {
		t.Fatalf("%s holds no release", goldenBlobsDir)
	}
	for name, v := range vectors {
		t.Run(name, func(t *testing.T) {
			if err := openGoldenVector(t.Context(), v); err != nil {
				reportSurface(t, frozen, "%s: the current code does not open it: %v", name, err)
			}
		})
	}
}

// recordingTB stands in for a test so the guard's verdict can be observed.
type recordingTB struct {
	testing.TB
	errors, logs int
}

func (r *recordingTB) Helper()               {}
func (r *recordingTB) Errorf(string, ...any) { r.errors++ }
func (r *recordingTB) Logf(string, ...any)   { r.logs++ }

func TestGoldenBlobs_FreezeSetting(t *testing.T) {
	for _, tc := range []struct {
		in      string
		frozen  bool
		refused bool
	}{
		{"", false, false}, {"0", false, false}, {"1", true, false},
		{"yes", false, true}, {"true", false, true}, {" 1", false, true},
	} {
		frozen, err := surfaceFrozen(tc.in)
		if frozen != tc.frozen || (err != nil) != tc.refused {
			t.Errorf("surfaceFrozen(%q) = %v, %v", tc.in, frozen, err)
		}
	}
}

// TestGoldenBlobs_TamperedBlob drives the guard with a blob the current code
// cannot open: unset it reports and passes, set it fails.
func TestGoldenBlobs_TamperedBlob(t *testing.T) {
	vectors, err := goldenVectors(goldenBlobsDir)
	if err != nil {
		t.Fatal(err)
	}
	for name, v := range vectors {
		t.Run(name, func(t *testing.T) {
			v.Sealed = bytes.Clone(v.Sealed)
			v.Sealed[len(v.Sealed)-1] ^= 1
			err := openGoldenVector(t.Context(), v)
			if err == nil {
				t.Fatal("a tampered sealed value opened")
			}
			unset, set := &recordingTB{TB: t}, &recordingTB{TB: t}
			reportSurface(unset, false, "%v", err)
			reportSurface(set, true, "%v", err)
			if unset.errors != 0 || unset.logs != 1 {
				t.Errorf("unset: %d errors, %d logs; want a log and no error", unset.errors, unset.logs)
			}
			if set.errors != 1 {
				t.Errorf("set: %d errors; want the failure", set.errors)
			}
		})
	}

	v := vectors[func() string {
		for k := range vectors {
			return k
		}
		return ""
	}()]
	v.EnvelopeVersion = 9
	if err := openGoldenVector(t.Context(), v); err == nil {
		t.Error("an envelope version outside the contract opened")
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
