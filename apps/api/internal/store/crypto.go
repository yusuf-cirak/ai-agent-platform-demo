package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log"
	"os"
	"sync"
)

// Secret encryption (AES-256-GCM) for integration credentials (MCP headers, later OAuth/git
// creds). The master key comes from SECRETS_KEY (base64, 32 bytes). If unset, a fixed dev key
// is used with a loud warning — prod MUST set SECRETS_KEY.
var (
	aeadOnce sync.Once
	aead     cipher.AEAD
)

func secretAEAD() cipher.AEAD {
	aeadOnce.Do(func() {
		key := loadSecretKey()
		block, err := aes.NewCipher(key)
		if err != nil {
			log.Fatalf("secrets: aes init: %v", err)
		}
		aead, err = cipher.NewGCM(block)
		if err != nil {
			log.Fatalf("secrets: gcm init: %v", err)
		}
	})
	return aead
}

func loadSecretKey() []byte {
	if b64 := os.Getenv("SECRETS_KEY"); b64 != "" {
		key, err := base64.StdEncoding.DecodeString(b64)
		if err == nil && len(key) == 32 {
			return key
		}
		log.Printf("secrets: SECRETS_KEY must be base64 of 32 bytes; ignoring")
	}
	log.Printf("secrets: WARNING SECRETS_KEY not set — using an insecure dev key; set SECRETS_KEY in production")
	// deterministic 32-byte dev key (NOT for production)
	return []byte("aaopDEVinsecureKEYdoNOTuseInProd")
}

// Encrypt returns base64(nonce || ciphertext) for a plaintext; "" -> "".
func Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	a := secretAEAD()
	nonce := make([]byte, a.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	ct := a.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(ct), nil
}

// Decrypt reverses Encrypt; "" -> "".
func Decrypt(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", nil
	}
	a := secretAEAD()
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", err
	}
	if len(raw) < a.NonceSize() {
		return "", errors.New("secrets: ciphertext too short")
	}
	nonce, ct := raw[:a.NonceSize()], raw[a.NonceSize():]
	pt, err := a.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", err
	}
	return string(pt), nil
}
