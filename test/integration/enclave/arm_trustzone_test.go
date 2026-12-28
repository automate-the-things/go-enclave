// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

//go:build integration && optee

package enclave_test

import (
	"context"
	"errors"
	"os"
	"testing"

	enclave "github.com/jeremyhahn/go-enclave"
	"github.com/jeremyhahn/go-enclave/backendtest"
)

// Covers backendtest against a backend registered as arm-trustzone on OP-TEE. Nothing in this binary registers one, and no make target runs this file.

// armTrustZoneRegistered is for a file that registers the backend in this
// process to set. No file in this package does, so it stays false.
var armTrustZoneRegistered bool

const (
	// armTrustZoneBackend is the name the harness looks the backend up under.
	armTrustZoneBackend = "arm-trustzone"
	// opteeEndpointVar names the variable that holds the TEE client endpoint,
	// such as the guest's /dev/tee0. armTrustZoneConfig assumes no path when it
	// is empty; TestMain then checks for /dev/tee0.
	opteeEndpointVar = "GO_ENCLAVE_OPTEE_ENDPOINT"
	// opteeRandomSize is the size of the handle the TA's rng command fills.
	opteeRandomSize = 32
)

// teeConnector is what the harness asks of the registered backend beyond the
// seam: a fresh backend bound to the TEE at endpoint, one per Config.New call.
type teeConnector interface {
	Connect(endpoint string) (enclave.Backend, error)
}

// teeRandom is how a connected backend makes a handle: n bytes from the TA's
// rng command (0x2), held in locked memory.
type teeRandom interface {
	Random(ctx context.Context, n int) (enclave.Handle, error)
}

// armTrustZoneConfig is the conformance run for two of the TA's commands,
// GET_INFO (0x1) behind Probe and GET_RANDOM (0x2) behind the one handle case. It fails with a
// typed error, never a skip, when the endpoint is unset, when registered
// reports that no file in the binary registers the backend, or when no backend
// is registered under the name: a skipped conformance run would read as a pass.
func armTrustZoneConfig(t *testing.T, registered bool) (backendtest.Config, error) {
	endpoint := os.Getenv(opteeEndpointVar)
	if endpoint == "" {
		return backendtest.Config{}, &backendtest.EndpointError{Variable: opteeEndpointVar}
	}
	if !registered {
		return backendtest.Config{}, &backendtest.RegistrationError{Backend: armTrustZoneBackend}
	}
	backend, err := enclave.Lookup(armTrustZoneBackend)
	if err != nil {
		return backendtest.Config{}, err
	}
	var connector teeConnector
	if !enclave.As(backend, &connector) {
		return backendtest.Config{}, &enclave.CapabilityError{Backend: armTrustZoneBackend, Capability: enclave.CapabilityProbe}
	}
	return backendtest.Config{
		New:                 func() (enclave.Backend, error) { return connector.Connect(endpoint) },
		BackendCapabilities: []enclave.Capability{enclave.CapabilityProbe},
		Handles: []backendtest.HandleCase{{
			Name: "rng",
			New: func(ctx context.Context, b enclave.Backend) (enclave.Handle, error) {
				var r teeRandom
				if !enclave.As(b, &r) {
					return nil, &enclave.CapabilityError{Backend: armTrustZoneBackend, Capability: enclave.CapabilityBytes}
				}
				return r.Random(ctx, opteeRandomSize)
			},
			Capabilities: []enclave.Capability{enclave.CapabilityBytes},
		}},
		Logf: t.Logf,
	}, nil
}

func TestBackendConformance_ArmTrustZoneOnOPTEE(t *testing.T) {
	cfg, err := armTrustZoneConfig(t, armTrustZoneRegistered)
	if err != nil {
		t.Fatalf("the arm-trustzone harness cannot run: %v", err)
	}
	if err := backendtest.TestBackend(context.Background(), cfg); err != nil {
		t.Fatalf("the arm-trustzone backend fails conformance: %v", err)
	}
}

func TestBackendConformance_ArmTrustZoneRefusesWithoutAnEndpoint(t *testing.T) {
	t.Setenv(opteeEndpointVar, "")
	_, err := armTrustZoneConfig(t, true)
	var unset *backendtest.EndpointError
	if !errors.Is(err, backendtest.ErrNoEndpoint) || !errors.As(err, &unset) || unset.Variable != opteeEndpointVar {
		t.Fatalf("armTrustZoneConfig with $%s empty = %v, want a *backendtest.EndpointError naming it", opteeEndpointVar, err)
	}
}

func TestBackendConformance_ArmTrustZoneRefusesWithoutARegistration(t *testing.T) {
	t.Setenv(opteeEndpointVar, "/dev/tee0")
	_, err := armTrustZoneConfig(t, false)
	var missing *backendtest.RegistrationError
	if !errors.Is(err, backendtest.ErrNoRegistration) || !errors.As(err, &missing) || missing.Backend != armTrustZoneBackend {
		t.Fatalf("armTrustZoneConfig without a registration = %v, want a *backendtest.RegistrationError naming %s", err, armTrustZoneBackend)
	}
}
