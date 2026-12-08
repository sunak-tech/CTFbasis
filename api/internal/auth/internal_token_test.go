package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

func TestDeriveInstanceToken(t *testing.T) {
	const (
		secretA   = "master-secret-alpha"
		secretB   = "master-secret-beta"
		instanceA = "11111111-1111-1111-1111-111111111111"
		instanceB = "22222222-2222-2222-2222-222222222222"
	)

	tokA1 := DeriveInstanceToken(secretA, instanceA)
	tokA2 := DeriveInstanceToken(secretA, instanceA)

	if tokA1 == "" {
		t.Fatal("expected non-empty derived token")
	}
	if tokA1 != tokA2 {
		t.Fatalf("expected deterministic output, got %q vs %q", tokA1, tokA2)
	}
	decoded, err := hex.DecodeString(tokA1)
	if err != nil {
		t.Fatalf("expected hex-encoded token, got decode error: %v", err)
	}
	if len(decoded) != sha256.Size {
		t.Fatalf("expected %d-byte SHA-256 HMAC, got %d bytes", sha256.Size, len(decoded))
	}

	// Verify domain prefix "ctfbasis-instance-v1:" is applied.
	mac := hmac.New(sha256.New, []byte(secretA))
	mac.Write([]byte("ctfbasis-instance-v1:" + instanceA))
	expectedHex := hex.EncodeToString(mac.Sum(nil))
	if tokA1 != expectedHex {
		t.Fatalf("derived token mismatch: got %q, want %q", tokA1, expectedHex)
	}

	// Different instance IDs must produce different tokens.
	tokB := DeriveInstanceToken(secretA, instanceB)
	if tokA1 == tokB {
		t.Fatalf("expected different tokens for different instance IDs, both were %q", tokA1)
	}

	// Different master secrets must produce different tokens.
	tokDiffSecret := DeriveInstanceToken(secretB, instanceA)
	if tokA1 == tokDiffSecret {
		t.Fatalf("expected different tokens for different secrets, both were %q", tokA1)
	}

	// Derived token must never equal raw master secret.
	if tokA1 == secretA {
		t.Fatal("derived token must not equal raw master secret")
	}
}

func TestVerifyInstanceToken(t *testing.T) {
	const (
		secret    = "master-secret-verify"
		instanceA = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"
		instanceB = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"
	)

	validA := DeriveInstanceToken(secret, instanceA)

	// Flip last hex character for tampered token test.
	tampered := validA[:len(validA)-1] + "0"
	if tampered == validA {
		tampered = validA[:len(validA)-1] + "1"
	}

	tests := []struct {
		name           string
		masterSecret   string
		instanceID     string
		candidateToken string
		want           bool
	}{
		{
			name:           "valid token matches",
			masterSecret:   secret,
			instanceID:     instanceA,
			candidateToken: validA,
			want:           true,
		},
		{
			name:           "wrong instance ID fails",
			masterSecret:   secret,
			instanceID:     instanceB,
			candidateToken: validA,
			want:           false,
		},
		{
			name:           "wrong master secret fails",
			masterSecret:   "other-secret",
			instanceID:     instanceA,
			candidateToken: validA,
			want:           false,
		},
		{
			name:           "tampered token fails",
			masterSecret:   secret,
			instanceID:     instanceA,
			candidateToken: tampered,
			want:           false,
		},
		{
			name:           "truncated token fails",
			masterSecret:   secret,
			instanceID:     instanceA,
			candidateToken: validA[:len(validA)-2],
			want:           false,
		},
		{
			name:           "raw master secret fails",
			masterSecret:   secret,
			instanceID:     instanceA,
			candidateToken: secret,
			want:           false,
		},
		{
			name:           "empty master secret fails",
			masterSecret:   "",
			instanceID:     instanceA,
			candidateToken: DeriveInstanceToken("", instanceA),
			want:           false,
		},
		{
			name:           "empty instance ID fails",
			masterSecret:   secret,
			instanceID:     "",
			candidateToken: DeriveInstanceToken(secret, ""),
			want:           false,
		},
		{
			name:           "empty candidate token fails",
			masterSecret:   secret,
			instanceID:     instanceA,
			candidateToken: "",
			want:           false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := VerifyInstanceToken(tc.masterSecret, tc.instanceID, tc.candidateToken)
			if got != tc.want {
				t.Fatalf("VerifyInstanceToken(%q, %q, %q) = %v, want %v",
					tc.masterSecret, tc.instanceID, tc.candidateToken, got, tc.want)
			}
		})
	}
}

func TestConstantTimeTokenEqual(t *testing.T) {
	tests := []struct {
		name     string
		expected string
		actual   string
		want     bool
	}{
		{
			name:     "exact match passes",
			expected: "secret-token-123",
			actual:   "secret-token-123",
			want:     true,
		},
		{
			name:     "same length mismatch fails",
			expected: "secret-token-123",
			actual:   "secret-token-124",
			want:     false,
		},
		{
			name:     "different length mismatch fails",
			expected: "secret-token-123",
			actual:   "secret-token",
			want:     false,
		},
		{
			name:     "empty expected and empty actual fails",
			expected: "",
			actual:   "",
			want:     false,
		},
		{
			name:     "empty expected and non-empty actual fails",
			expected: "",
			actual:   "something",
			want:     false,
		},
		{
			name:     "non-empty expected and empty actual fails",
			expected: "secret-token-123",
			actual:   "",
			want:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ConstantTimeTokenEqual(tc.expected, tc.actual)
			if got != tc.want {
				t.Fatalf("ConstantTimeTokenEqual(%q, %q) = %v, want %v",
					tc.expected, tc.actual, got, tc.want)
			}
		})
	}
}
