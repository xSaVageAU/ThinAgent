//go:build !windows

package secrets

// On non-Windows platforms, secrets.json is stored with 0600 permissions.
// TODO: wire macOS Keychain / Linux Secret Service when targeting those OSes.
func protect(plain []byte) ([]byte, error) { return plain, nil }
func unprotect(enc []byte) ([]byte, error) { return enc, nil }
