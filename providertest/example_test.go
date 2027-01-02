// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package providertest_test

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	enclave "github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/providertest"
)

// ExampleTestProvider runs the conformance suite against the software
// provider, which serves both sealing modes. In a provider's own test, pass
// t.Context() and t.Logf, as the provider guide shows; an example discards
// the notes, since anything Logf printed would be checked as output.
//
// The suite calls New for each check and never releases what New returned, so
// the example keeps every provider and destroys them all once the run is over.
// Each one that was used holds locked memory until then.
func ExampleTestProvider() {
	var providers []enclave.SoftwareProvider
	defer func() {
		for _, p := range providers {
			if err := p.Destroy(); err != nil {
				fmt.Println("not released:", err)
			}
		}
	}()

	cfg := providertest.Config{
		New: func() (any, error) {
			p := enclave.NewSoftwareProvider()
			providers = append(providers, p)
			return p, nil
		},
		Modes: []enclave.Mode{
			enclave.ModeRootKey,
			enclave.ModePerOperation,
		},
		Logf: func(string, ...any) {},
	}
	// The residue sweep runs only on Linux; elsewhere it is unmeasured, and
	// the run would return an error matching ErrNotMeasured.
	if runtime.GOOS != "linux" {
		cfg.SkipResidueSweep = "the residue sweep runs only on Linux"
	}

	if err := providertest.TestProvider(context.Background(), cfg); err != nil {
		fmt.Println("does not conform:", err)
		return
	}
	fmt.Println("conforms")
	// Output: conforms
}

// ExampleTestProvider_invalidConfig shows the refusal of a Config the suite
// cannot run: one with no New and no Modes.
func ExampleTestProvider_invalidConfig() {
	err := providertest.TestProvider(context.Background(), providertest.Config{})
	fmt.Println(errors.Is(err, providertest.ErrInvalidConfig))
	// Output: true
}
