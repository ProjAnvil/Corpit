package crypto

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateKeyPair(t *testing.T) {
	kp, err := GenerateKeyPair()
	require.NoError(t, err)
	assert.Contains(t, kp.PublicKeyPEM, "PUBLIC KEY")
	assert.Contains(t, kp.PrivateKeyPEM, "PRIVATE KEY")
}

func TestEncryptDecrypt(t *testing.T) {
	kp, err := GenerateKeyPair()
	require.NoError(t, err)

	original := "sk-proj-abc123xyz456"
	encrypted, err := Encrypt(kp.PublicKeyPEM, original)
	require.NoError(t, err)
	assert.NotEqual(t, original, encrypted)

	decrypted, err := Decrypt(kp.PrivateKeyPEM, encrypted)
	require.NoError(t, err)
	assert.Equal(t, original, decrypted)
}

func TestEncryptDecrypt_EmptyString(t *testing.T) {
	kp, err := GenerateKeyPair()
	require.NoError(t, err)

	encrypted, err := Encrypt(kp.PublicKeyPEM, "")
	require.NoError(t, err)

	decrypted, err := Decrypt(kp.PrivateKeyPEM, encrypted)
	require.NoError(t, err)
	assert.Equal(t, "", decrypted)
}

func TestDecrypt_InvalidCiphertext(t *testing.T) {
	kp, err := GenerateKeyPair()
	require.NoError(t, err)

	_, err = Decrypt(kp.PrivateKeyPEM, "not-valid-base64!!!")
	assert.Error(t, err)
}

func TestDecrypt_WrongKey(t *testing.T) {
	kp1, err := GenerateKeyPair()
	require.NoError(t, err)
	kp2, err := GenerateKeyPair()
	require.NoError(t, err)

	encrypted, err := Encrypt(kp1.PublicKeyPEM, "secret")
	require.NoError(t, err)

	_, err = Decrypt(kp2.PrivateKeyPEM, encrypted)
	assert.Error(t, err)
}

func TestMaskAPIKey(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"sk-proj-abc123xyz456def", "sk-p****6def"},
		{"short", "****"},
		{"12345678", "****"},
		{"123456789", "1234****6789"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.expected, MaskAPIKey(tt.input))
	}
}
