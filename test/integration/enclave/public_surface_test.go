// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build integration

package enclave_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// goldenBlobsDir is testdata/golden-blobs from this package's directory.
var goldenBlobsDir = filepath.Join("..", "..", "..", "testdata", "golden-blobs")

// TestPublicSurfaceStability_GoldenBlobsRecorded holds the golden sealed blobs
// to their record: every release directory is named in RECORD.md with the
// command that produced it, every recorded release has its directory, and each
// directory holds both vector files with at least one sealed value. The root
// package's unit tests open the blobs; this checks that the record and the
// directories name the same releases.
func TestPublicSurfaceStability_GoldenBlobsRecorded(t *testing.T) {
	record, err := os.ReadFile(filepath.Join(goldenBlobsDir, "RECORD.md"))
	if err != nil {
		t.Fatalf("reading the golden-blob record: %v", err)
	}
	recorded := map[string]bool{}
	for _, line := range strings.Split(string(record), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 5 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`v") {
			continue
		}
		release := strings.Trim(strings.TrimSpace(cells[1]), "`")
		if strings.TrimSpace(cells[len(cells)-2]) == "" {
			t.Errorf("RECORD.md: %s names no command", release)
		}
		recorded[release] = true
	}
	if len(recorded) == 0 {
		t.Fatal("RECORD.md records no release")
	}

	entries, err := os.ReadDir(goldenBlobsDir)
	if err != nil {
		t.Fatalf("listing %s: %v", goldenBlobsDir, err)
	}
	dirs := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dirs[e.Name()] = true
		if !recorded[e.Name()] {
			t.Errorf("testdata/golden-blobs/%s is not in RECORD.md", e.Name())
		}
		for _, f := range []string{"root-key.json", "software-provider.json"} {
			var v struct {
				Vectors []struct {
					Sealed string `json:"sealed"`
				} `json:"vectors"`
			}
			data, err := os.ReadFile(filepath.Join(goldenBlobsDir, e.Name(), f))
			if err != nil {
				t.Errorf("%s: %v", e.Name(), err)
				continue
			}
			if err := json.Unmarshal(data, &v); err != nil {
				t.Errorf("%s/%s: %v", e.Name(), f, err)
				continue
			}
			if len(v.Vectors) == 0 || v.Vectors[0].Sealed == "" {
				t.Errorf("%s/%s holds no sealed value", e.Name(), f)
			}
		}
	}
	for r := range recorded {
		if !dirs[r] {
			t.Errorf("RECORD.md names %s, which has no directory", r)
		}
	}
}
