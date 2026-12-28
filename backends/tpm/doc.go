// Package tpm is go-enclave's TPM 2.0 KeyProtector provider.
//
// A [KeyProtector] seals each data-encryption key into a TPM sealed-data
// object under a transient ECC P-256 storage primary whose template carries
// the label "go-enclave v1 TPM KeyProtector", so only a parent derived from
// that template, under the same owner seed, can load the blob. The label is not
// a secret: any process that can open the TPM and use the owner hierarchy can
// derive the same parent, so access to the TPM is the authority to seal and
// open blobs. The provider serves [enclave.ModePerOperation] only:
//
//	tp, err := tpm.Open("") // /dev/tpmrm0
//	if err != nil {
//		return err
//	}
//	defer tp.Close()
//	sealer, err := enclave.NewSealer(enclave.WithKeyProtector(tp))
//
// The provider makes no persistent handle: every call derives the parent from
// the owner hierarchy's seed and flushes the handles it made before it returns.
// If the TPM refuses a flush, the call fails and the handle stays loaded until
// the next call or [KeyProtector.Close] removes it. On a TPM without a resource
// manager, the same holds for the handles of an interrupted call whose recovery
// fails.
//
// The provider authorizes the owner hierarchy with an empty password. On a TPM
// whose owner authorization is set, Protect and Unprotect return an error
// matching [ErrCommandFailed].
//
// Clearing the TPM changes the seed, and every blob sealed before then is
// refused with an error matching [enclave.ErrSealedAuthentication].
//
// Only Linux is supported: elsewhere [Open] returns an error matching
// [ErrUnsupportedPlatform].
//
// The provider lives in its own module, so the go-enclave root module gains
// no dependency on go-tpm.
package tpm
