package core

import (
	"crypto/aes"
	"crypto/cipher"
	"regexp"
	"testing"
)

const pbkdf2SaltSize = 16

func TestEncrypt_EmbedsSalt(t *testing.T) {
	// Ciphertext must be salt | nonce | data | GCM-tag: the key is derived
	// with a random salt, which has to travel with the ciphertext.
	passphrase := "test-passphrase"
	plaintext := []byte("hello")

	ct, err := Encrypt(plaintext, passphrase)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	block, _ := aes.NewCipher(make([]byte, 32))
	gcm, _ := cipher.NewGCM(block)
	want := pbkdf2SaltSize + gcm.NonceSize() + len(plaintext) + gcm.Overhead()
	if len(ct) != want {
		t.Errorf("ciphertext len = %d, want %d (salt %d + nonce %d + data %d + tag %d)",
			len(ct), want, pbkdf2SaltSize, gcm.NonceSize(), len(plaintext), gcm.Overhead())
	}
}

func TestRandomKey_ConsecutiveCalls_ProduceDistinctKeys(t *testing.T) {
	// 1000 keys of 256 bits must never collide.
	seen := make(map[string]struct{}, 1000)
	for i := range 1000 {
		k := RandomKey()
		if _, dup := seen[k]; dup {
			t.Fatalf("RandomKey produced duplicate after %d iterations", i)
		}
		seen[k] = struct{}{}
	}
}

func TestRandomKey_Is64LowercaseHexChars(t *testing.T) {
	hexPattern := regexp.MustCompile(`^[0-9a-f]{64}$`)
	for i := 0; i < 10; i++ {
		if key := RandomKey(); !hexPattern.MatchString(key) {
			t.Errorf("iteration %d: expected 64 lowercase hex characters, got %q", i, key)
		}
	}
}

func TestEncryptionDecryption(t *testing.T) {
	useTestLogger(t, LoggerConfig{Debug: false, Color: false})
	passphrase := `secret`
	message := `the secret message`

	enc, err := Encrypt([]byte(message), passphrase)
	if err != nil {
		t.Errorf("Encryption error %v", err)
	}
	encB64, err := EncryptToBase64([]byte(message), passphrase)
	if err != nil {
		t.Errorf("Encryption base 64 error %v", err)
	}

	dec, err := Decrypt(enc, passphrase)
	if err != nil {
		t.Errorf("Encryption base 64 error %v", err)
	}
	decB64, err := DecryptBase64(encB64, passphrase)
	if err != nil {
		t.Errorf("Encryption base 64 error %v", err)
	}
	if string(decB64) != message || string(dec) != message {
		t.Errorf("Expected '%s', got dec='%s' b64='%s'", message, string(dec), string(decB64))
	}

}
func TestDecrypt_ShortInput(t *testing.T) {
	passphrase := "secret"

	// inputs shorter than the AES-GCM nonce size (12 bytes) must return an
	// error, not panic
	inputs := [][]byte{
		{},
		[]byte("short"),
		make([]byte, 11),
	}
	for _, input := range inputs {
		_, err := Decrypt(input, passphrase)
		if err == nil {
			t.Errorf("Decrypt(%q) should return an error for input shorter than nonce size", input)
		}
	}
}

func TestDecrypt_TruncatedPayload(t *testing.T) {
	passphrase := "secret"

	// gcm nonce is 12 bytes; the minimum well-formed ciphertext is
	// kdfSaltSize(16) + nonceSize(12) + GCM-tag(16) = 44 bytes.
	cases := []struct {
		name  string
		input []byte
	}{
		{"exactly salt size", make([]byte, kdfSaltSize)},
		{"salt plus partial nonce", make([]byte, kdfSaltSize+6)},
		{"salt plus full nonce no ciphertext", make([]byte, kdfSaltSize+12)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Decrypt(tc.input, passphrase)
			if err == nil {
				t.Errorf("Decrypt(%d bytes) should return an error", len(tc.input))
			}
		})
	}
}

func TestDecrypt_CorruptedAEADTag(t *testing.T) {
	passphrase := "secret"
	plaintext := []byte("hello")

	ct, err := Encrypt(plaintext, passphrase)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Flip the last byte of the AEAD tag, which sits at the very end of ct.
	corrupted := make([]byte, len(ct))
	copy(corrupted, ct)
	corrupted[len(corrupted)-1] ^= 0xff

	_, err = Decrypt(corrupted, passphrase)
	if err == nil {
		t.Error("Decrypt with corrupted AEAD tag should return an error")
	}
}

func TestDecryptBase64_InvalidBase64Variants(t *testing.T) {
	passphrase := "secret"

	cases := []struct {
		name  string
		input string
	}{
		{"empty string", ""},
		{"whitespace", "   "},
		{"non-base64 chars", "!@#$%^&*()"},
		{"truncated padding", "YQ="},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecryptBase64(tc.input, passphrase)
			if err == nil {
				t.Errorf("DecryptBase64(%q) should return an error", tc.input)
			}
		})
	}
}

func TestDecryptionError(t *testing.T) {
	useTestLogger(t, LoggerConfig{Debug: false, Color: false})
	passphrase := `secret`
	message := `the secret message`

	enc, err := Encrypt([]byte(message), passphrase)
	if err != nil {
		t.Errorf("Encryption error %v", err)
	}
	encB64, err := EncryptToBase64([]byte(message), passphrase)
	if err != nil {
		t.Errorf("Encryption base 64 error %v", err)
	}

	_, err = Decrypt(enc, `the wrong key`)
	if err == nil {
		t.Errorf("An error was expected (decrypt using wrong key)")
	}
	_, err = Decrypt([]byte(`not encrypted!`), passphrase)
	if err == nil {
		t.Errorf("An error was expected (decrypt an invalid value)")
	}
	_, err = DecryptBase64(encB64, `the wrong key`)
	if err == nil {
		t.Errorf("An error was expected (decrypt base64 using invalid key)")
	}
	_, err = DecryptBase64(`not base64`, passphrase)
	if err == nil {
		t.Errorf("An error was expected (decrypt base64 an invalid base64)")
	}

}
