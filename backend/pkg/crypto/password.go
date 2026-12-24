package crypto

import (
	"crypto/md5"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// Supported legacy password algorithms migrated from V2Board / Xboard.
const (
	AlgoBcrypt     = ""
	AlgoMD5        = "md5"
	AlgoSHA256     = "sha256"
	AlgoMD5Salt    = "md5salt"
	AlgoSHA256Salt = "sha256salt"
)

// DefaultBcryptCost matches Laravel's default BCRYPT_ROUNDS=10.
const DefaultBcryptCost = bcrypt.DefaultCost

// ErrPasswordTooLong is returned when a password exceeds bcrypt's 72-byte limit.
var ErrPasswordTooLong = errors.New("password exceeds maximum length of 72 bytes")

// HashPassword hashes a plaintext password with bcrypt at DefaultBcryptCost.
func HashPassword(password string) (string, error) {
	if len(password) > 72 {
		return "", ErrPasswordTooLong
	}
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), DefaultBcryptCost)
	if err != nil {
		return "", err
	}
	return string(hashed), nil
}

// VerifyPassword verifies password against hash using algo and optional salt.
// Supports bcrypt ($2y$, $2a$, $2b$) and constant-time legacy md5/sha256/md5salt/sha256salt.
func VerifyPassword(algo, salt, password, hash string) bool {
	if hash == "" {
		return false
	}

	normalizedAlgo := strings.ToLower(strings.TrimSpace(algo))
	switch normalizedAlgo {
	case "", "bcrypt":
		// Go's x/crypto/bcrypt natively supports $2a$, $2b$, and PHP's $2y$ prefixes.
		return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil

	case AlgoMD5:
		sum := md5.Sum([]byte(password))
		computed := hex.EncodeToString(sum[:])
		return constantTimeHexEqual(computed, hash)

	case AlgoSHA256:
		sum := sha256.Sum256([]byte(password))
		computed := hex.EncodeToString(sum[:])
		return constantTimeHexEqual(computed, hash)

	case AlgoMD5Salt:
		sum := md5.Sum([]byte(password + salt))
		computed := hex.EncodeToString(sum[:])
		return constantTimeHexEqual(computed, hash)

	case AlgoSHA256Salt:
		sum := sha256.Sum256([]byte(password + salt))
		computed := hex.EncodeToString(sum[:])
		return constantTimeHexEqual(computed, hash)

	default:
		return false
	}
}

// NeedsRehash reports whether a verified credential should be transparently
// upgraded to standard bcrypt (e.g., any legacy algorithm or low bcrypt cost).
func NeedsRehash(algo, hash string) bool {
	normalizedAlgo := strings.ToLower(strings.TrimSpace(algo))
	if normalizedAlgo != "" && normalizedAlgo != "bcrypt" {
		return true
	}
	cost, err := bcrypt.Cost([]byte(hash))
	if err != nil {
		return true
	}
	return cost < DefaultBcryptCost
}

func constantTimeHexEqual(computedLower, stored string) bool {
	storedLower := strings.ToLower(strings.TrimSpace(stored))
	if len(computedLower) != len(storedLower) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(computedLower), []byte(storedLower)) == 1
}
