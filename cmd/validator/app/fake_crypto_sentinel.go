//go:build fake_crypto

package app

// The fake BLS backend accepts any signature, so it must never reach a released
// binary. This reference is deliberately undefined: the build fails naming it.
var _ = fakeCryptoMustNotBeBuiltIntoTheValidatorClient
