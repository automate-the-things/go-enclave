// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// modulesInOrder lists the kit's modules in dir in load order: guest-image.sh
// names each <n>-<module>.ko.zst, n counting from 1 in the order pins.sh
// gives, so a module loads after what it depends on and the tdx_guest driver
// after its dependencies.
func modulesInOrder(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("modules: %w", err)
	}
	type mod struct {
		n    int
		path string
	}
	mods := make([]mod, 0, len(entries))
	for _, e := range entries {
		num, _, ok := strings.Cut(e.Name(), "-")
		n, err := strconv.Atoi(num)
		if !ok || err != nil || n <= 0 || e.IsDir() {
			return nil, fmt.Errorf("modules: %s is not named <n>-<module>", e.Name())
		}
		mods = append(mods, mod{n, filepath.Join(dir, e.Name())})
	}
	if len(mods) == 0 {
		return nil, fmt.Errorf("modules: %s is empty; the guest needs the tdx_guest driver", dir)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].n < mods[j].n })
	out := make([]string, len(mods))
	for i, m := range mods {
		if m.n != i+1 {
			return nil, fmt.Errorf("modules: no module %d before %s", i+1, filepath.Base(m.path))
		}
		out[i] = m.path
	}
	return out, nil
}
