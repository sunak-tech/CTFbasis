package auth

import "testing"

func TestIssueTokenPair_TokenTypes(t *testing.T) {
	const (
		userID = "00000000-0000-0000-0000-000000000001"
		role   = "player"
		secret = "0123456789abcdef0123456789abcdef"
	)

	pair, err := IssueTokenPair(userID, role, secret, 60)
	if err != nil {
		t.Fatalf("IssueTokenPair failed: %v", err)
	}

	accessClaims, err := ParseClaims(pair.AccessToken, secret)
	if err != nil {
		t.Fatalf("ParseClaims(access) failed: %v", err)
	}
	if accessClaims.TokenType != TokenTypeAccess {
		t.Fatalf("access TokenType = %q, want %q", accessClaims.TokenType, TokenTypeAccess)
	}
	if accessClaims.UserID != userID {
		t.Fatalf("access UserID = %q, want %q", accessClaims.UserID, userID)
	}
	if accessClaims.Role != role {
		t.Fatalf("access Role = %q, want %q", accessClaims.Role, role)
	}

	refreshClaims, err := ParseClaims(pair.RefreshToken, secret)
	if err != nil {
		t.Fatalf("ParseClaims(refresh) failed: %v", err)
	}
	if refreshClaims.TokenType != TokenTypeRefresh {
		t.Fatalf("refresh TokenType = %q, want %q", refreshClaims.TokenType, TokenTypeRefresh)
	}
	if refreshClaims.UserID != userID {
		t.Fatalf("refresh UserID = %q, want %q", refreshClaims.UserID, userID)
	}
	if refreshClaims.Role != "" {
		t.Fatalf("refresh Role = %q, want empty string", refreshClaims.Role)
	}
}
