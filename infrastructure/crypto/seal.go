// Package crypto seals small secrets the server keeps, such as webhook addresses and tokens.
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// webhookSecretKeyLabel keeps the sealing key apart from every other key derived from the same
// secret, so no token signed with one can be read with another.
const webhookSecretKeyLabel = "retroxide/webhook-secret/v1"

// sealVersion is the first byte of everything sealed, naming how it was sealed.
const sealVersion byte = 1

// ErrUnreadable is returned for anything that cannot be opened: tampered with, sealed with
// another key, cut short, or of an unknown version.
var ErrUnreadable = errors.New("sealed secret cannot be read")

// Sealer encrypts with AES-256-GCM under a key derived from the server's secret. Sealed data is
// version | 12-byte nonce | ciphertext.
type Sealer struct {
	aead cipher.AEAD
}

// NewSealer derives the sealing key from secret.
func NewSealer(secret string) (*Sealer, error) {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(webhookSecretKeyLabel))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, fmt.Errorf("creating sealing cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("creating sealing cipher: %w", err)
	}
	return &Sealer{aead: aead}, nil
}

// Seal encrypts plain with a fresh random nonce.
func (sealer *Sealer) Seal(plain []byte) ([]byte, error) {
	nonce := make([]byte, sealer.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("reading nonce: %w", err)
	}
	sealed := append([]byte{sealVersion}, nonce...)
	return sealer.aead.Seal(sealed, nonce, plain, []byte{sealVersion}), nil
}

// Open decrypts what Seal returned, or returns ErrUnreadable.
func (sealer *Sealer) Open(sealed []byte) ([]byte, error) {
	nonceSize := sealer.aead.NonceSize()
	if len(sealed) < 1+nonceSize+sealer.aead.Overhead() || sealed[0] != sealVersion {
		return nil, ErrUnreadable
	}
	plain, err := sealer.aead.Open(nil, sealed[1:1+nonceSize], sealed[1+nonceSize:], sealed[:1])
	if err != nil {
		return nil, ErrUnreadable
	}
	return plain, nil
}
