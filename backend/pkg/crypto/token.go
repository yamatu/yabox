package crypto

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const (
	// SessionTokenBytes produces a 48-byte (96-char hex) opaque session token.
	SessionTokenBytes = 48
	// SubTokenBytes produces a 16-byte (32-char lowercase hex) Xboard-compatible subscription token.
	SubTokenBytes = 16
)

var (
	ErrInvalidJWT     = errors.New("invalid jwt token")
	ErrEmptyJWTSecret = errors.New("jwt secret is empty")
)

// RandomHex returns n cryptographically random bytes encoded as 2*n lowercase hex characters.
func RandomHex(n int) (string, error) {
	if n <= 0 {
		return "", errors.New("length must be positive")
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// GenerateSessionToken creates a 48-byte opaque hex token and its SHA-256 hex digest.
func GenerateSessionToken() (plain string, hash string, err error) {
	plain, err = RandomHex(SessionTokenBytes)
	if err != nil {
		return "", "", err
	}
	return plain, HashToken(plain), nil
}

// GenerateSubToken creates a 32-character lowercase hex subscription token.
func GenerateSubToken() (string, error) {
	return RandomHex(SubTokenBytes)
}

// GenerateUUID returns a new RFC 4122 version 4 UUID string.
func GenerateUUID() string {
	return uuid.NewString()
}

// GenerateRandomCode generates a cryptographically random string of length characters
// drawn uniformly from alphabet. If alphabet is empty, uppercase alphanumeric is used.
func GenerateRandomCode(length int, alphabet string) (string, error) {
	if length <= 0 {
		return "", errors.New("length must be positive")
	}
	if alphabet == "" {
		alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	}
	maxIdx := big.NewInt(int64(len(alphabet)))
	out := make([]byte, length)
	for i := 0; i < length; i++ {
		idx, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[idx.Int64()]
	}
	return string(out), nil
}

// GenerateOTP generates a cryptographically random numeric OTP of the given digit count.
// For 6 digits, matches Xboard's range 100000..999999.
func GenerateOTP(digits int) (string, error) {
	if digits <= 0 {
		digits = 6
	}
	if digits == 1 {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		return n.String(), nil
	}
	minVal := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits-1)), nil)
	maxVal := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	span := new(big.Int).Sub(maxVal, minVal)
	offset, err := rand.Int(rand.Reader, span)
	if err != nil {
		return "", err
	}
	return new(big.Int).Add(minVal, offset).String(), nil
}

// HashToken returns the lowercase SHA-256 hex digest of a raw token string,
// compatible with Laravel Sanctum's personal_access_tokens.token column.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// StripBearerPrefix removes an optional case-insensitive "Bearer " prefix and trims spaces.
func StripBearerPrefix(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 7 && strings.EqualFold(s[:7], "Bearer ") {
		return strings.TrimSpace(s[7:])
	}
	return s
}

// ParseSanctumToken splits an optional "{id}|{plainTextToken}" Laravel Sanctum token.
// If no valid numeric ID prefix is present, hasID is false and plain is the trimmed token.
func ParseSanctumToken(raw string) (id uint64, plain string, hasID bool) {
	s := StripBearerPrefix(raw)
	pipe := strings.IndexByte(s, '|')
	if pipe <= 0 || pipe == len(s)-1 {
		return 0, s, false
	}
	parsedID, err := strconv.ParseUint(s[:pipe], 10, 64)
	if err != nil || parsedID == 0 {
		return 0, s, false
	}
	return parsedID, s[pipe+1:], true
}

// ConstantTimeEqual compares two strings in constant time without leaking length via early exit.
func ConstantTimeEqual(a, b string) bool {
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	hashMatch := subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
	rawMatch := subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
	return hashMatch && rawMatch
}

// JWTClaims holds standard Yabox HS256 JWT payload fields.
type JWTClaims struct {
	UserID  int64  `json:"uid"`
	Role    string `json:"role,omitempty"`
	TokenID uint64 `json:"tid,omitempty"`
	jwt.RegisteredClaims
}

// SignJWT creates an HS256-signed JWT with the given secret and TTL.
func SignJWT(secret string, userID int64, role string, tokenID uint64, ttl time.Duration) (string, error) {
	if secret == "" {
		return "", ErrEmptyJWTSecret
	}
	now := time.Now().UTC()
	claims := JWTClaims{
		UserID:  userID,
		Role:    role,
		TokenID: tokenID,
		RegisteredClaims: jwt.RegisteredClaims{
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(ttl)),
			ID:        GenerateUUID(),
		},
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return tok.SignedString([]byte(secret))
}

// ParseJWT verifies an HS256 JWT signature and standard time claims.
func ParseJWT(secret, tokenStr string) (*JWTClaims, error) {
	if secret == "" {
		return nil, ErrEmptyJWTSecret
	}
	tokenStr = StripBearerPrefix(tokenStr)
	if tokenStr == "" {
		return nil, ErrInvalidJWT
	}
	claims := &JWTClaims{}
	parsed, err := jwt.ParseWithClaims(tokenStr, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("%w: unexpected signing method %v", ErrInvalidJWT, t.Header["alg"])
		}
		return []byte(secret), nil
	})
	if err != nil || !parsed.Valid {
		return nil, ErrInvalidJWT
	}
	return claims, nil
}
