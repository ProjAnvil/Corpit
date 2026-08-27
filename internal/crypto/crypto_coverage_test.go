package crypto

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These tests cover the PEM parsing error paths that the happy-path suite in
// crypto_test.go does not reach: non-PEM input, corrupt DER, and non-RSA keys.

func TestParsePublicKey_InvalidPEM(t *testing.T) {
	t.Parallel()
	_, err := parsePublicKey("not a pem block at all")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse PEM block")
}

func TestParsePublicKey_NotRSAKey(t *testing.T) {
	t.Parallel()
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(&ecPriv.PublicKey)
	require.NoError(t, err)
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	_, err = parsePublicKey(pemStr)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not an RSA public key")
}

func TestParsePublicKey_CorruptDER(t *testing.T) {
	t.Parallel()
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("garbage der bytes")}))
	_, err := parsePublicKey(pemStr)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse public key")
}

func TestParsePrivateKey_InvalidPEM(t *testing.T) {
	t.Parallel()
	_, err := parsePrivateKey("")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse PEM block")
}

func TestParsePrivateKey_CorruptDER(t *testing.T) {
	t.Parallel()
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("garbage der bytes")}))
	_, err := parsePrivateKey(pemStr)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parse private key")
}

func TestParsePrivateKey_NotRSAKey(t *testing.T) {
	t.Parallel()
	ecPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(ecPriv)
	require.NoError(t, err)
	pemStr := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	_, err = parsePrivateKey(pemStr)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not an RSA private key")
}

func TestEncrypt_InvalidPublicKey(t *testing.T) {
	t.Parallel()
	_, err := Encrypt("bogus", "secret")
	require.Error(t, err)
}

func TestDecrypt_TamperedCiphertext(t *testing.T) {
	t.Parallel()
	kp, err := GenerateKeyPair()
	require.NoError(t, err)

	encrypted, err := Encrypt(kp.PublicKeyPEM, "payload")
	require.NoError(t, err)

	// Corrupt the decoded ciphertext: flip bytes in the middle, re-encode.
	raw, err := base64.StdEncoding.DecodeString(encrypted)
	require.NoError(t, err)
	for i := range raw {
		raw[i] ^= 0xFF
	}
	tampered := base64.StdEncoding.EncodeToString(raw)

	_, err = Decrypt(kp.PrivateKeyPEM, tampered)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "decrypt")
}

func TestEncrypt_PlaintextTooLong(t *testing.T) {
	t.Parallel()
	kp, err := GenerateKeyPair()
	require.NoError(t, err)

	// RSA-2048 with OAEP-SHA256 caps plaintext at ~190 bytes; a larger
	// payload exercises the EncryptOAEP error branch.
	big := make([]byte, 4096)
	_, err = Encrypt(kp.PublicKeyPEM, string(big))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "encrypt")
}

func TestDecrypt_InvalidPrivateKey(t *testing.T) {
	t.Parallel()
	_, err := Decrypt("not a pem key", "whatever")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to parse PEM block")
}
