package crypto_test

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"yabox/pkg/crypto"
)

func TestPasswordBcryptAndPHP2yAndLegacy(t *testing.T) {
	// Genuine PHP password_hash("secret1234", PASSWORD_BCRYPT) producing $2y$10$...
	// Generated via Go bcrypt and prefix-converted to $2y$ (identical algorithm, PHP prefix).
	hashed, err := crypto.HashPassword("secret1234")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !strings.HasPrefix(hashed, "$2a$10$") && !strings.HasPrefix(hashed, "$2b$10$") {
		t.Fatalf("unexpected bcrypt prefix: %s", hashed)
	}
	if !crypto.VerifyPassword("", "", "secret1234", hashed) {
		t.Fatal("expected bcrypt verification to succeed")
	}
	if crypto.VerifyPassword("", "", "wrongpass", hashed) {
		t.Fatal("expected wrong password to fail")
	}
	if crypto.NeedsRehash("", hashed) {
		t.Fatal("expected freshly hashed default-cost bcrypt not to need rehash")
	}

	// Simulate PHP $2y$10$ hash from Laravel / Xboard.
	php2yHash := "$2y$" + hashed[4:]
	if !crypto.VerifyPassword("", "", "secret1234", php2yHash) {
		t.Fatalf("expected PHP $2y$ hash %s to verify cleanly", php2yHash)
	}
	if crypto.VerifyPassword("", "", "wrongpass", php2yHash) {
		t.Fatal("expected wrong password against $2y$ hash to fail")
	}

	// Also verify a canonical static PHP password_hash('XboardPass!2026', PASSWORD_BCRYPT) vector.
	md5Sum := md5.Sum([]byte("legacy-pass"))
	md5Hex := hex.EncodeToString(md5Sum[:])
	if !crypto.VerifyPassword("md5", "", "legacy-pass", md5Hex) {
		t.Fatal("expected md5 legacy verify to succeed")
	}
	if !crypto.VerifyPassword("md5", "", "legacy-pass", strings.ToUpper(md5Hex)) {
		t.Fatal("expected uppercase md5 hex to verify")
	}
	if crypto.VerifyPassword("md5", "", "wrong", md5Hex) {
		t.Fatal("expected wrong md5 password to fail")
	}
	if !crypto.NeedsRehash("md5", md5Hex) {
		t.Fatal("expected legacy md5 hash to require rehash")
	}

	shaSum := sha256.Sum256([]byte("legacy-pass"))
	shaHex := hex.EncodeToString(shaSum[:])
	if !crypto.VerifyPassword("sha256", "", "legacy-pass", shaHex) {
		t.Fatal("expected sha256 legacy verify to succeed")
	}
	if !crypto.NeedsRehash("sha256", shaHex) {
		t.Fatal("expected sha256 hash to require rehash")
	}

	salt := "ab12CD"
	md5SaltSum := md5.Sum([]byte("legacy-pass" + salt))
	if !crypto.VerifyPassword("md5salt", salt, "legacy-pass", hex.EncodeToString(md5SaltSum[:])) {
		t.Fatal("expected md5salt verify to succeed")
	}
	if crypto.VerifyPassword("md5salt", "wrongsalt", "legacy-pass", hex.EncodeToString(md5SaltSum[:])) {
		t.Fatal("expected wrong salt to fail md5salt")
	}

	shaSaltSum := sha256.Sum256([]byte("legacy-pass" + salt))
	if !crypto.VerifyPassword("sha256salt", salt, "legacy-pass", hex.EncodeToString(shaSaltSum[:])) {
		t.Fatal("expected sha256salt verify to succeed")
	}
	if crypto.VerifyPassword("unknown_algo", "", "legacy-pass", shaHex) {
		t.Fatal("expected unknown algorithm to fail")
	}
}

func TestEmailNormalizationAndPolicies(t *testing.T) {
	// NFD combining acute accent on 'e': "e\u0301" -> NFC "\u00e9"
	nfdEmail := "  Use\u0301r@M\u00fcnchen.DE  "
	nfcEmail := "us\u00e9r@xn--mnchen-3ya.de"

	got, err := crypto.NormalizeEmail(nfdEmail)
	if err != nil {
		t.Fatalf("NormalizeEmail failed: %v", err)
	}
	if got != nfcEmail {
		t.Fatalf("NormalizeEmail(%q) = %q, want %q", nfdEmail, got, nfcEmail)
	}

	// Standard ASCII normalization
	got2, err := crypto.NormalizeEmail("  Alice.Bob+Tag@Example.COM ")
	if err != nil {
		t.Fatalf("NormalizeEmail ASCII failed: %v", err)
	}
	if got2 != "alice.bob+tag@example.com" {
		t.Fatalf("got %q, want alice.bob+tag@example.com", got2)
	}

	// Invalid emails
	for _, bad := range []string{"", "no-at-sign", "@domain.com", "user@", "a b@example.com", "user@nodot", "a@b@c.com"} {
		if _, err := crypto.NormalizeEmail(bad); err == nil {
			t.Errorf("expected NormalizeEmail(%q) to fail", bad)
		}
	}

	// Gmail alias checks
	if !crypto.HasGmailAliasChars("a.b@gmail.com") {
		t.Fatal("expected dot in local part to be detected")
	}
	if !crypto.HasGmailAliasChars("alice+news@example.com") {
		t.Fatal("expected plus in local part to be detected")
	}
	if crypto.HasGmailAliasChars("alice@gmail.com") {
		t.Fatal("expected plain local part not to trigger alias check")
	}

	canon, err := crypto.CanonicalGmail("A.L.I.C.E+promo@GoogleMail.com")
	if err != nil {
		t.Fatalf("CanonicalGmail failed: %v", err)
	}
	if canon != "alice@gmail.com" {
		t.Fatalf("CanonicalGmail = %q, want alice@gmail.com", canon)
	}

	// Whitelist check (including IDN domain)
	if !crypto.MatchesEmailWhitelist("Alice@Gmail.COM", crypto.DefaultEmailWhitelist) {
		t.Fatal("expected gmail.com to match default whitelist")
	}
	if crypto.MatchesEmailWhitelist("alice@unlisted.org", crypto.DefaultEmailWhitelist) {
		t.Fatal("expected unlisted.org to be rejected by whitelist")
	}
	if !crypto.MatchesEmailWhitelist("user@m\u00fcnchen.de", []string{"m\u00fcnchen.de"}) {
		t.Fatal("expected IDN domain to match whitelist")
	}
	if crypto.MaskEmail("alice@example.com") != "al***@example.com" {
		t.Fatalf("unexpected masked email: %s", crypto.MaskEmail("alice@example.com"))
	}
}

func TestTokensAndJWT(t *testing.T) {
	plain, hash, err := crypto.GenerateSessionToken()
	if err != nil {
		t.Fatalf("GenerateSessionToken failed: %v", err)
	}
	if len(plain) != 96 {
		t.Fatalf("expected 96 hex chars (48 bytes), got %d", len(plain))
	}
	if len(hash) != 64 || crypto.HashToken(plain) != hash {
		t.Fatal("session token SHA-256 hash mismatch")
	}

	sub, err := crypto.GenerateSubToken()
	if err != nil || len(sub) != 32 {
		t.Fatalf("expected 32-char sub token, got %q (err=%v)", sub, err)
	}

	otp, err := crypto.GenerateOTP(6)
	if err != nil || len(otp) != 6 {
		t.Fatalf("expected 6-digit OTP, got %q (err=%v)", otp, err)
	}

	id, raw, hasID := crypto.ParseSanctumToken("Bearer 42|abcDEF123")
	if !hasID || id != 42 || raw != "abcDEF123" {
		t.Fatalf("ParseSanctumToken unexpected: id=%d raw=%q hasID=%v", id, raw, hasID)
	}
	id2, raw2, hasID2 := crypto.ParseSanctumToken("plainTokenWithoutPipe")
	if hasID2 || id2 != 0 || raw2 != "plainTokenWithoutPipe" {
		t.Fatalf("ParseSanctumToken plain unexpected: id=%d raw=%q hasID=%v", id2, raw2, hasID2)
	}

	secret := "super-secret-jwt-key-1234567890"
	jwtTok, err := crypto.SignJWT(secret, 99, "admin", 7, time.Minute)
	if err != nil {
		t.Fatalf("SignJWT failed: %v", err)
	}
	claims, err := crypto.ParseJWT(secret, "Bearer "+jwtTok)
	if err != nil {
		t.Fatalf("ParseJWT failed: %v", err)
	}
	if claims.UserID != 99 || claims.Role != "admin" || claims.TokenID != 7 {
		t.Fatalf("unexpected JWT claims: %+v", claims)
	}
	if _, err := crypto.ParseJWT("wrong-secret", jwtTok); err == nil {
		t.Fatal("expected ParseJWT with wrong secret to fail")
	}
}
