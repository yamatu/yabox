package crypto

import (
	"errors"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/text/unicode/norm"
)

// ErrInvalidEmail indicates an email failed structural or IDNA UTS#46 validation.
var ErrInvalidEmail = errors.New("invalid email address")

// DefaultEmailWhitelist mirrors Xboard's Dict::EMAIL_WHITELIST_SUFFIX_DEFAULT.
var DefaultEmailWhitelist = []string{
	"gmail.com",
	"qq.com",
	"163.com",
	"yahoo.com",
	"sina.com",
	"126.com",
	"outlook.com",
	"yeah.net",
	"foxmail.com",
}

// uts46Profile matches PHP's:
// idn_to_ascii(..., IDNA_USE_STD3_RULES | IDNA_CHECK_BIDI | IDNA_CHECK_CONTEXTJ |
// IDNA_NONTRANSITIONAL_TO_ASCII, INTL_IDNA_VARIANT_UTS46)
var uts46Profile = idna.New(
	idna.MapForLookup(),
	idna.StrictDomainName(true),
	idna.ValidateLabels(true),
	idna.VerifyDNSLength(true),
	idna.BidiRule(),
	idna.CheckJoiners(true),
	idna.Transitional(false),
)

// NormalizeEmail implements the exact canonical identity normalization rule from
// Xboard's User::normalizeEmail:
//  1. Trim surrounding whitespace
//  2. Unicode NFC normalize
//  3. Split on last '@'
//  4. Lowercase local part + NFC normalize
//  5. Convert domain via UTS#46 IDNA ToASCII (non-transitional, STD3, Bidi, ContextJ) + lowercase
func NormalizeEmail(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrInvalidEmail
	}

	nfc := norm.NFC.String(trimmed)
	at := strings.LastIndexByte(nfc, '@')
	if at <= 0 || at == len(nfc)-1 {
		return "", ErrInvalidEmail
	}

	localRaw := nfc[:at]
	domainRaw := nfc[at+1:]

	// Reject whitespace or control characters in either part.
	for _, r := range localRaw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", ErrInvalidEmail
		}
	}
	for _, r := range domainRaw {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", ErrInvalidEmail
		}
	}
	if strings.ContainsRune(localRaw, '@') {
		return "", ErrInvalidEmail
	}

	local := norm.NFC.String(strings.ToLower(localRaw))
	if local == "" || len(local) > 64 {
		return "", ErrInvalidEmail
	}

	// Trim trailing dot? Reject leading/trailing dot or empty labels.
	if strings.HasPrefix(domainRaw, ".") || strings.HasSuffix(domainRaw, ".") || !strings.Contains(domainRaw, ".") {
		return "", ErrInvalidEmail
	}

	asciiDomain, err := uts46Profile.ToASCII(domainRaw)
	if err != nil {
		return "", ErrInvalidEmail
	}
	asciiDomain = strings.ToLower(asciiDomain)
	if asciiDomain == "" || !strings.Contains(asciiDomain, ".") || len(asciiDomain) > 253 {
		return "", ErrInvalidEmail
	}

	return local + "@" + asciiDomain, nil
}

// SplitEmail returns the normalized local and ASCII domain parts of an email.
func SplitEmail(raw string) (local, domain string, err error) {
	normalized, err := NormalizeEmail(raw)
	if err != nil {
		return "", "", err
	}
	at := strings.LastIndexByte(normalized, '@')
	return normalized[:at], normalized[at+1:], nil
}

// HasGmailAliasChars reports whether the email local-part contains '.' or '+'.
// This matches Xboard's email_gmail_limit_enable behavior (rejects dot/+ aliases).
func HasGmailAliasChars(email string) bool {
	local, _, err := SplitEmail(email)
	if err != nil {
		return false
	}
	return strings.ContainsAny(local, ".+")
}

// CanonicalGmail returns the canonicalized address for Gmail/Googlemail accounts
// (stripping dots and '+tag' in the local part, normalizing googlemail.com -> gmail.com).
// For non-Gmail domains, returns the standard NormalizeEmail result.
func CanonicalGmail(email string) (string, error) {
	local, domain, err := SplitEmail(email)
	if err != nil {
		return "", err
	}
	if domain == "googlemail.com" {
		domain = "gmail.com"
	}
	if domain == "gmail.com" {
		if plus := strings.IndexByte(local, '+'); plus >= 0 {
			local = local[:plus]
		}
		local = strings.ReplaceAll(local, ".", "")
		if local == "" {
			return "", ErrInvalidEmail
		}
	}
	return local + "@" + domain, nil
}

// MatchesEmailWhitelist checks whether email's normalized domain is in allowedDomains.
// An empty allowedDomains slice allows all valid emails.
func MatchesEmailWhitelist(email string, allowedDomains []string) bool {
	_, domain, err := SplitEmail(email)
	if err != nil {
		return false
	}
	if len(allowedDomains) == 0 {
		return true
	}
	for _, entry := range allowedDomains {
		candidate := strings.TrimSpace(entry)
		candidate = strings.TrimPrefix(candidate, "@")
		if candidate == "" {
			continue
		}
		asciiCand, err := uts46Profile.ToASCII(norm.NFC.String(candidate))
		if err != nil {
			continue
		}
		if strings.EqualFold(domain, strings.ToLower(asciiCand)) {
			return true
		}
	}
	return false
}

// MaskEmail returns a privacy-safe redacted email string (e.g. "al***@example.com").
func MaskEmail(email string) string {
	at := strings.LastIndexByte(email, '@')
	if at <= 0 {
		return "***"
	}
	local := []rune(email[:at])
	domain := email[at:]
	if len(local) <= 2 {
		return string(local[:1]) + "***" + domain
	}
	return string(local[:2]) + "***" + domain
}
