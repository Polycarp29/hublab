// Package secret encrypts what shouldn't be readable in the database or its backups.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
)

type Box struct{ aead cipher.AEAD }

// Open loads the key kept in dir, or makes one.
func Open(dir string) (*Box, error) {
	path := filepath.Join(dir, "secrets.key")
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		rand.Read(key)
		f, ferr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if ferr != nil {
			return nil, ferr
		}
		_, err = f.Write(key)
		err = errors.Join(err, f.Sync(), f.Close())
	}
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("secrets.key is damaged: put back a copy, or remove it and enter the settings of your apps again")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead}, nil
}

// Seal encrypts. about ties the result to where it belongs, so that it can't be put elsewhere.
func (b *Box) Seal(text, about string) []byte {
	nonce := make([]byte, b.aead.NonceSize())
	rand.Read(nonce)
	return b.aead.Seal(nonce, nonce, []byte(text), []byte(about))
}

func (b *Box) Open(sealed []byte, about string) (string, error) {
	if len(sealed) == 0 {
		return "", nil
	}
	n := b.aead.NonceSize()
	if len(sealed) < n {
		return "", errors.New("these settings are damaged")
	}
	out, err := b.aead.Open(nil, sealed[:n], sealed[n:], []byte(about))
	if err != nil {
		return "", errors.New("these settings can't be decrypted: the hub's key is not the one they were saved with")
	}
	return string(out), nil
}
