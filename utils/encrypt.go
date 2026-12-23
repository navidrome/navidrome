package utils

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
)

func Encrypt(ctx context.Context, encKey []byte, data string) (string, error) {
	plaintext := []byte(data)

	block, err := aes.NewCipher(encKey)
	if err != nil {
		slog.ErrorContext(ctx, "Could not create a cipher", "error", err)
		return "", err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		slog.ErrorContext(ctx, "Could not create a GCM", "user", err)
		return "", err
	}

	nonce := make([]byte, aesGCM.NonceSize())
	if _, err = io.ReadFull(rand.Reader, nonce); err != nil {
		slog.ErrorContext(ctx, "Could generate nonce", "error", err)
		return "", err
	}

	ciphertext := aesGCM.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(ciphertext), nil
}

func Decrypt(ctx context.Context, encKey []byte, encData string) (value string, err error) {
	// Recover from any panics
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("decryption panicked")
		}
	}()

	enc, _ := base64.StdEncoding.DecodeString(encData)

	block, err := aes.NewCipher(encKey)
	if err != nil {
		slog.ErrorContext(ctx, "Could not create a cipher", "error", err)
		return "", err
	}

	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		slog.ErrorContext(ctx, "Could not create a GCM", "error", err)
		return "", err
	}

	nonceSize := aesGCM.NonceSize()
	nonce, ciphertext := enc[:nonceSize], enc[nonceSize:]

	plaintext, err := aesGCM.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		slog.ErrorContext(ctx, "Could not decrypt password", "error", err)
		return "", err
	}

	return string(plaintext), nil
}
