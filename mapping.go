// Copyright (c) 2025 Jeremy Hahn
// Copyright (c) 2025 Automate The Things, LLC
//
// SPDX-License-Identifier: Apache-2.0
//
// This file is part of go-enclave. Use of this source code is governed by the
// Apache License, Version 2.0, that can be found in the LICENSE file.

package enclave

import (
	"crypto/rand"
	"errors"
	"math"
	"os"
)

// Fault-injection seams: each is one system call or construction step with no
// side effects of its own, reassigned only by this package's tests.
var (
	lockMemory      = sysLock
	unlockMemory    = sysUnlock
	protectMemory   = sysProtect
	unmapMemory     = sysUnmap
	excludeCoreDump = excludeFromCoreDump
	excludeFork     = excludeFromFork
	fillCanary      = randomCanary
)

// randomCanary fills b from crypto/rand.
func randomCanary(b []byte) error {
	_, err := rand.Read(b)
	return err
}

// pageSize is the mapping granularity and the RLIMIT_MEMLOCK accounting unit.
var pageSize = int64(os.Getpagesize())

// maxInt is the largest int, the ceiling a whole mapping has to fit under.
const maxInt = int64(^uint(0) >> 1)

// LockedSize reports the locked memory an n-byte enclave consumes (n rounded
// up to a page, guard pages excluded), for sizing an [Allocator] budget:
// NewAllocator(100 * LockedSize(32)). It returns 0 for an impossible size.
func LockedSize(n int) int64 {
	locked, ok := lockedSize(int64(n))
	if !ok {
		return 0
	}
	return locked
}

// lockedSize returns n rounded up to a whole page and whether a mapping of
// that size plus two guard pages fits in an int. It divides before multiplying
// because n+pageSize-1 can overflow and wrap negative.
func lockedSize(n int64) (int64, bool) {
	if n <= 0 {
		return 0, false
	}
	pages := (n-1)/pageSize + 1
	if pages > math.MaxInt64/pageSize {
		return 0, false
	}
	locked := pages * pageSize
	if locked > maxInt-2*pageSize {
		return 0, false
	}
	return locked, true
}

// mapping is one guarded, locked allocation, not safe for concurrent use:
//
//	| preguard | canary … data | postguard |
//	|<- page ->|<-- innerLen ->|<- page  ->|
type mapping struct {
	// memory is the whole allocation. Every other slice is a sub-slice of it.
	memory []byte
	// data is the caller-visible region.
	data []byte
	// inner is the locked region: canary plus data, a whole number of pages.
	inner []byte
	// preguard and postguard are the pages either side of inner, inaccessible
	// from the end of construction until release.
	preguard  []byte
	postguard []byte
	// canary is the slack ahead of data, verified on release. It is empty when
	// data fills whole pages.
	canary []byte
	// mutable records whether inner is writable.
	mutable bool
	// corrupted is sticky until the pages are gone: the check that sets it
	// wipes the canary and guards, so it cannot be repeated on a retry.
	corrupted bool
	// verified records that the check ran and the mapping was wiped.
	verified bool
	// wiped records that the material is gone while the pages are still held.
	wiped bool
	// unlocked records that inner is not mlock'd. A retry must not unlock
	// again: Windows' VirtualUnlock refuses unlocked pages (ERROR_NOT_LOCKED).
	unlocked bool
	// kernelLocked records that the kernel itself keeps inner in RAM, as it
	// does secretmem pages. They are never mlock'd or munlock'd, so unlocked
	// is true, yet their budget charge is kept until they are unmapped.
	kernelLocked bool
	// abandoned marks a mapping a failed construction gave up. No caller holds
	// it, so a refused munlock does not stop its munmap.
	abandoned bool
}

// newMapping maps, locks and guards a zeroed, mutable region for size bytes.
// It returns ErrInvalidSize for a size that cannot be mapped. Any later failure
// matches ErrLockedMemoryUnavailable and rolls back what it took; pages the
// rollback could not unmap travel in the error as a pagesHeldError.
func newMapping(size int) (*mapping, error) {
	innerLen, ok := lockedSize(int64(size))
	if !ok {
		return nil, ErrInvalidSize
	}
	return mapLocked(size, innerLen)
}

// mapLocked is newMapping for a caller that has already rounded size up to
// innerLen with lockedSize, as the allocator does to charge its budget.
func mapLocked(size int, innerLen int64) (*mapping, error) {
	return mapBacked(size, innerLen, nil)
}

// mapBacked is mapLocked with back, when non-nil, replacing inner's anonymous pages before anything is locked.
func mapBacked(size int, innerLen int64, back func(inner []byte) error) (*mapping, error) {
	total := int(innerLen) + 2*int(pageSize)

	// Anonymous pages arrive zero-filled.
	memory, err := sysMap(total)
	if err != nil {
		return nil, &LockedMemoryError{Cause: err}
	}

	page := int(pageSize)
	inner := memory[page : page+int(innerLen) : page+int(innerLen)]
	m := &mapping{
		memory:    memory,
		inner:     inner,
		preguard:  memory[0:page:page],
		postguard: memory[page+int(innerLen) : total : total],
		// data ends inner, so the byte after it is the postguard.
		data:    inner[len(inner)-size : len(inner) : len(inner)],
		canary:  inner[0 : len(inner)-size : len(inner)-size],
		mutable: true,
	}

	locked := false
	if back != nil {
		// Set before back runs: a back that mapped secretmem and then
		// failed leaves unevictable pages, and one that failed earlier leaves
		// anonymous pages whose charge is kept until the sweep, the
		// fail-closed side.
		m.kernelLocked = true
		if err := back(m.inner); err != nil {
			return nil, m.abandon(err, locked)
		}
		// Secretmem pages are unevictable whether or not the kernel marks
		// the mapping VM_LOCKED, which depends on its version. mlock would
		// fail: its populate step is the GUP path secretmem refuses. So
		// inner is never mlock'd or munlock'd here.
		m.unlocked = true
	} else {
		// Lock before anything sensitive is written.
		if err := lockMemory(m.inner); err != nil {
			return nil, m.abandon(err, locked)
		}
		locked = true
	}

	if err := excludeCoreDump(m.inner); err != nil {
		return nil, m.abandon(err, locked)
	}

	if err := excludeFork(m.memory); err != nil {
		return nil, m.abandon(err, locked)
	}

	// Random, so an overflow cannot reproduce it with a predictable pattern.
	if err := fillCanary(m.canary); err != nil {
		return nil, m.abandon(err, locked)
	}

	copyConstantTime(m.preguard, m.canary)
	copyConstantTime(m.postguard, m.canary)

	if err := protectMemory(m.preguard, protNoAccess); err != nil {
		return nil, m.abandon(err, locked)
	}
	if err := protectMemory(m.postguard, protNoAccess); err != nil {
		return nil, m.abandon(err, locked)
	}

	return m, nil
}

// abandon rolls back an empty, partially built mapping and returns cause with any cleanup failure.
func (m *mapping) abandon(cause error, locked bool) error {
	failure := error(&LockedMemoryError{Cause: cause})
	if errors.As(cause, new(*MemfdSecretError)) {
		// The secretmem backend's own typed failure, not locked memory's.
		failure = cause
	}

	var cleanup []error
	m.unlocked = !locked
	if !m.unlocked {
		if err := unlockMemory(m.inner); err != nil {
			cleanup = append(cleanup, &LockedMemoryError{Cause: err})
		} else {
			m.unlocked = true
		}
	}
	mapped := false
	if err := unmapMemory(m.memory); err != nil {
		cleanup = append(cleanup, &LockedMemoryError{Cause: err})
		mapped = true
	}
	if cleanup == nil {
		return failure
	}

	report := withCleanupFailure(failure, cleanup...)
	if !mapped {
		// Unmapped, so nothing is held, a refused munlock included.
		return report
	}
	m.verified, m.wiped, m.abandoned = true, true, true
	return &pagesHeldError{err: report, locked: !m.unlocked || m.kernelLocked, orphan: m}
}

// freeze makes the data region read-only, so a write through a retained slice
// faults instead of silently corrupting the material. It is idempotent.
func (m *mapping) freeze() error {
	if !m.mutable {
		return nil
	}
	if err := protectMemory(m.inner, protReadOnly); err != nil {
		return &LockedMemoryError{Cause: err}
	}
	m.mutable = false
	return nil
}

// wipeAndVerify zeroes the data, checks the canary and guards, then zeroes the
// whole mapping. Once that has completed, a repeat call only reports its verdict.
func (m *mapping) wipeAndVerify() error {
	if m.verified {
		if m.corrupted {
			return ErrEnclaveCorrupted
		}
		return nil
	}

	// Wipe a writable data region first, with no syscall that can be denied,
	// so a refused mprotect below cannot leave an unfrozen enclave's material
	// behind. Only the data: the canary is still needed for the check.
	if m.mutable {
		Wipe(m.data)
		m.wiped = true
	}

	// The guards are PROT_NONE and a frozen inner is read-only. A refusal is
	// handled by release.
	if err := protectMemory(m.memory, protReadWrite); err != nil {
		return err
	}
	m.mutable = true

	Wipe(m.data)

	// OR'd in, never assigned: corrupted is sticky.
	m.corrupted = m.corrupted ||
		!equalConstantTime(m.preguard, m.postguard) ||
		!equalConstantTime(m.preguard[:len(m.canary)], m.canary)

	Wipe(m.memory)

	// Set before the error return: the guards and canary are now zero, so the
	// check cannot be redone if a later step fails.
	m.wiped = true
	m.verified = true

	if m.corrupted {
		return ErrEnclaveCorrupted
	}
	return nil
}

// release wipes and verifies, munlocks and munmaps. A refused munmap keeps the
// mapping for a retry, and so does a refused munlock unless it is abandoned.
func (m *mapping) release() error {
	// Step 1. Corruption falls through and is reported once the pages are
	// gone; any other error is the refused mprotect.
	if err := m.wipeAndVerify(); err != nil && !errors.Is(err, ErrEnclaveCorrupted) {
		// A frozen region under a denied mprotect is unmapped unwiped; the kernel zeroes the pages before reuse.
		if uerr := unmapMemory(m.memory); uerr != nil {
			// Refused too: keep everything for a retry.
			return &pagesHeldError{
				err:    withCleanupFailure(&LockedMemoryError{Cause: err}, &LockedMemoryError{Cause: uerr}),
				locked: !m.unlocked || m.kernelLocked,
			}
		}

		wiped := m.wiped
		m.forget()
		if wiped {
			// A writable region was wiped before the refusal: the material
			// is gone and so are the pages. Only the canary check was
			// skipped, and the canary holds no material.
			return nil
		}
		// The raw OS error, not a LockedMemoryError, so this matches only
		// ErrReleasedWithoutWipe and never reads as "pages still held".
		return &UnwipedReleaseError{Cause: err}
	}

	// Step 2. An enclave stops at a refused unlock; an abandoned mapping goes
	// on to the munmap, which drops the lock, rather than strand a locked
	// orphan while munlock stays refused.
	var unlockErr error
	if !m.unlocked {
		if err := unlockMemory(m.inner); err != nil {
			if !m.abandoned {
				return m.held(&LockedMemoryError{Cause: err})
			}
			unlockErr = err
		} else {
			m.unlocked = true
		}
	}

	// Step 3.
	if err := unmapMemory(m.memory); err != nil {
		held := error(&LockedMemoryError{Cause: err})
		if unlockErr != nil {
			held = withCleanupFailure(&LockedMemoryError{Cause: unlockErr}, held)
		}
		return m.held(held)
	}

	// The pages are gone: the only place the sticky flags may be cleared.
	corrupted := m.corrupted
	m.forget()

	if corrupted {
		return ErrEnclaveCorrupted
	}
	return nil
}

// forget clears the mapping; call it only after a successful unmap.
func (m *mapping) forget() {
	m.memory, m.data, m.inner = nil, nil, nil
	m.preguard, m.postguard, m.canary = nil, nil, nil
	m.mutable, m.corrupted, m.verified, m.unlocked = false, false, false, false
	m.wiped, m.abandoned, m.kernelLocked = false, false, false
}

// held wraps a refused unlock or unmap as a pagesHeldError, reported with any
// corruption already detected.
func (m *mapping) held(err error) error {
	if m.corrupted {
		err = withCleanupFailure(ErrEnclaveCorrupted, err)
	}
	return &pagesHeldError{err: err, locked: !m.unlocked || m.kernelLocked}
}
