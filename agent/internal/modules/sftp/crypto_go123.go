// Package sftp crypto helpers: Go 1.24+ stdlib crypto/rand Read is deprecated
// in favor of crypto/rand Text/Bytes helpers; keep one small shim so the
// module builds on Go 1.23 (agent go.mod pins 1.23).
package sftp

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"fmt"
)

// readRandomHook lets tests inject entropy failure (nil = real random).
var readRandomHook func([]byte) (int, error)

func readRandom(b []byte) (int, error) {
	if readRandomHook != nil {
		return readRandomHook(b)
	}
	return rand.Read(b)
}

func base64Encode(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func base64Decode(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

// aesGCM encrypts plaintext under key/nonce, returning ciphertext and tag.
func aesGCM(key, nonce, plaintext []byte) (ct, tag []byte, err error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, nil, fmt.Errorf("sftp: nonce size mismatch")
	}
	full := gcm.Seal(nil, nonce, plaintext, nil)
	split := len(full) - gcm.Overhead()
	return full[:split], full[split:], nil
}

// aesGCMOpen decrypts ciphertext+tag under key/nonce.
func aesGCMOpen(key, nonce, ct, tag []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(nonce) != gcm.NonceSize() {
		return nil, fmt.Errorf("sftp: nonce size mismatch")
	}
	return gcm.Open(nil, nonce, append(append([]byte{}, ct...), tag...), nil)
}
