package enclave

import (
	"errors"
	"strings"
	"testing"
)

// TestNewImportSpec pins the option validation every Importer shares:
// an unknown purpose and a key purpose without a valid algorithm are
// refused with ErrInvalidImport and a zero spec, and options apply in
// order.
func TestNewImportSpec(t *testing.T) {
	tooLong := Algorithm(strings.Repeat("a", maxBackendName+1))
	longest := Algorithm(strings.Repeat("a", maxBackendName))

	refused := []struct {
		name string
		opts []ImportOption
	}{
		{"data key without algorithm", []ImportOption{WithPurpose(PurposeDataKey)}},
		{"wrapping key without algorithm", []ImportOption{WithPurpose(PurposeWrappingKey)}},
		{"unknown purpose", []ImportOption{WithPurpose("bogus")}},
		{"unknown purpose with algorithm", []ImportOption{WithPurpose("bogus"), WithAlgorithm(AlgorithmAES256GCM)}},
		{"empty purpose with algorithm", []ImportOption{WithPurpose(""), WithAlgorithm(AlgorithmAES256GCM)}},
		{"no options", nil},
		{"nil option", []ImportOption{WithPurpose(PurposeMaterial), nil}},
		{"material with algorithm", []ImportOption{WithPurpose(PurposeMaterial), WithAlgorithm(AlgorithmAES256GCM)}},
		{"data key uppercase algorithm", []ImportOption{WithPurpose(PurposeDataKey), WithAlgorithm("AES")}},
		{"wrapping key uppercase algorithm", []ImportOption{WithPurpose(PurposeWrappingKey), WithAlgorithm("AES")}},
		{"data key leading dash", []ImportOption{WithPurpose(PurposeDataKey), WithAlgorithm("-x")}},
		{"data key trailing dash", []ImportOption{WithPurpose(PurposeDataKey), WithAlgorithm("x-")}},
		{"wrapping key leading dash", []ImportOption{WithPurpose(PurposeWrappingKey), WithAlgorithm("-x")}},
		{"wrapping key trailing dash", []ImportOption{WithPurpose(PurposeWrappingKey), WithAlgorithm("x-")}},
		{"data key algorithm too long", []ImportOption{WithPurpose(PurposeDataKey), WithAlgorithm(tooLong)}},
		{"wrapping key algorithm too long", []ImportOption{WithPurpose(PurposeWrappingKey), WithAlgorithm(tooLong)}},
		{"later option clears algorithm", []ImportOption{WithPurpose(PurposeDataKey), WithAlgorithm(AlgorithmAES256GCM), WithAlgorithm("")}},
		{"later option sets unknown purpose", []ImportOption{WithPurpose(PurposeMaterial), WithPurpose("bogus")}},
	}
	for _, tc := range refused {
		t.Run("refused/"+tc.name, func(t *testing.T) {
			spec, err := NewImportSpec(tc.opts...)
			if !errors.Is(err, ErrInvalidImport) {
				t.Fatalf("NewImportSpec err = %v, want ErrInvalidImport", err)
			}
			if spec != (ImportSpec{}) {
				t.Fatalf("NewImportSpec spec = %+v, want zero", spec)
			}
		})
	}

	accepted := []struct {
		name string
		opts []ImportOption
		want ImportSpec
	}{
		{"material", []ImportOption{WithPurpose(PurposeMaterial)},
			ImportSpec{Purpose: PurposeMaterial}},
		{"data key", []ImportOption{WithPurpose(PurposeDataKey), WithAlgorithm(AlgorithmAES256GCM)},
			ImportSpec{Purpose: PurposeDataKey, Algorithm: AlgorithmAES256GCM}},
		{"wrapping key", []ImportOption{WithPurpose(PurposeWrappingKey), WithAlgorithm(AlgorithmAES256GCM)},
			ImportSpec{Purpose: PurposeWrappingKey, Algorithm: AlgorithmAES256GCM}},
		{"algorithm before purpose", []ImportOption{WithAlgorithm(AlgorithmAES256GCM), WithPurpose(PurposeDataKey)},
			ImportSpec{Purpose: PurposeDataKey, Algorithm: AlgorithmAES256GCM}},
		{"algorithm at the name limit", []ImportOption{WithPurpose(PurposeDataKey), WithAlgorithm(longest)},
			ImportSpec{Purpose: PurposeDataKey, Algorithm: longest}},
		{"later purpose overrides", []ImportOption{
			WithPurpose("bogus"), WithAlgorithm(AlgorithmAES256GCM), WithPurpose(PurposeWrappingKey),
		}, ImportSpec{Purpose: PurposeWrappingKey, Algorithm: AlgorithmAES256GCM}},
		{"later algorithm overrides", []ImportOption{
			WithPurpose(PurposeDataKey), WithAlgorithm("AES"), WithAlgorithm(AlgorithmAES256GCM),
		}, ImportSpec{Purpose: PurposeDataKey, Algorithm: AlgorithmAES256GCM}},
		{"later option clears algorithm for material", []ImportOption{
			WithPurpose(PurposeDataKey), WithAlgorithm(AlgorithmAES256GCM), WithPurpose(PurposeMaterial), WithAlgorithm(""),
		}, ImportSpec{Purpose: PurposeMaterial}},
	}
	for _, tc := range accepted {
		t.Run("accepted/"+tc.name, func(t *testing.T) {
			spec, err := NewImportSpec(tc.opts...)
			if err != nil {
				t.Fatalf("NewImportSpec err = %v, want nil", err)
			}
			if spec != tc.want {
				t.Fatalf("NewImportSpec spec = %+v, want %+v", spec, tc.want)
			}
		})
	}
}
