package protocol

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

const (
	// DefaultECHPublicName is the default outer SNI embedded in generated ECHConfigList payloads.
	DefaultECHPublicName = "cloudflare-ech.com"

	// TLS ECH draft-13 / RFC 9460 wire constants (used by Sing-box, Mihomo, Xray, Go crypto/tls).
	echVersionDraft13 uint16 = 0xfe0d
	hpkeKEMX25519     uint16 = 0x0020 // DHKEM(X25519, HKDF-SHA256)
	hpkeKDFHKDFSHA256 uint16 = 0x0001
	hpkeAEADAES128GCM uint16 = 0x0001
	hpkeAEADAES256GCM uint16 = 0x0002
	hpkeAEADChaCha20  uint16 = 0x0003
)

// RealityKeyPair holds an X25519 keypair and random hex ShortID formatted
// identically to `xray x25519` and `sing-box generate reality-keypair` (RawURL base64).
type RealityKeyPair struct {
	PrivateKey string `json:"private_key"`
	PublicKey  string `json:"public_key"`
	ShortID    string `json:"short_id"`
}

// GenerateRealityKeyPair generates a cryptographically secure X25519 Reality keypair
// (32-byte raw keys encoded with base64.RawURLEncoding) and an 8-byte (16 hex char) ShortID.
func GenerateRealityKeyPair() (*RealityKeyPair, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate x25519 reality key: %w", err)
	}
	shortID, err := GenerateShortID(8)
	if err != nil {
		return nil, err
	}
	return &RealityKeyPair{
		PrivateKey: base64.RawURLEncoding.EncodeToString(priv.Bytes()),
		PublicKey:  base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()),
		ShortID:    shortID,
	}, nil
}

// DeriveRealityPublicKey computes the X25519 public key (RawURL base64) from a RawURL base64 private key.
func DeriveRealityPublicKey(privateKeyB64 string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(privateKeyB64))
	if err != nil {
		// Also accept padded standard base64url if provided by operators.
		raw, err = base64.URLEncoding.DecodeString(strings.TrimSpace(privateKeyB64))
		if err != nil {
			return "", fmt.Errorf("decode reality private key: %w", err)
		}
	}
	priv, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", fmt.Errorf("invalid x25519 private key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), nil
}

// GenerateShortID returns byteLen random bytes encoded as lowercase hex (clamped to 1..8 bytes = 2..16 hex chars).
func GenerateShortID(byteLen int) (string, error) {
	if byteLen <= 0 {
		byteLen = 8
	}
	if byteLen > 8 {
		byteLen = 8
	}
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate short_id: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// ECHKeyPair holds an X25519 HPKE private key (PEM + base64) and a valid RFC 9460
// ECHConfigList (raw base64 + PEM block) ready for Sing-box, Mihomo, and Go TLS servers.
type ECHKeyPair struct {
	Config     string `json:"config"`      // base64-encoded ECHConfigList (for Mihomo / ClashMeta / DNS HTTPS record)
	ConfigPEM  string `json:"config_pem"`  // PEM-wrapped "ECH CONFIGS" block (for Sing-box / Xboard)
	Key        string `json:"key"`         // base64-encoded raw 32-byte X25519 HPKE private key
	KeyPEM     string `json:"key_pem"`     // PEM-wrapped PKCS#8 "PRIVATE KEY" (and standard server key)
	PublicName string `json:"public_name"` // outer SNI embedded inside the ECHConfig
	ConfigID   uint8  `json:"config_id"`
}

// GenerateECHKeyPair generates a real X25519 HPKE keypair and RFC-compliant ECHConfigList.
func GenerateECHKeyPair(publicName string) (*ECHKeyPair, error) {
	pubName := strings.TrimSpace(publicName)
	if pubName == "" {
		pubName = DefaultECHPublicName
	}
	if len(pubName) > 255 {
		return nil, errors.New("ech public_name exceeds 255 bytes")
	}

	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate x25519 ech key: %w", err)
	}

	var cfgIDBuf [1]byte
	if _, err := rand.Read(cfgIDBuf[:]); err != nil {
		return nil, fmt.Errorf("generate ech config_id: %w", err)
	}
	configID := cfgIDBuf[0]

	configListBytes, err := marshalECHConfigList(configID, priv.PublicKey().Bytes(), pubName)
	if err != nil {
		return nil, err
	}

	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, fmt.Errorf("marshal ech pkcs8 private key: %w", err)
	}

	configPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "ECH CONFIGS",
		Bytes: configListBytes,
	}))
	keyPEM := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8DER,
	}))

	return &ECHKeyPair{
		Config:     base64.StdEncoding.EncodeToString(configListBytes),
		ConfigPEM:  strings.TrimSpace(configPEM),
		Key:        base64.StdEncoding.EncodeToString(priv.Bytes()),
		KeyPEM:     strings.TrimSpace(keyPEM),
		PublicName: pubName,
		ConfigID:   configID,
	}, nil
}

// marshalECHConfigList constructs an RFC 9460 / draft-ietf-tls-esni-13 ECHConfigList wire payload.
func marshalECHConfigList(configID uint8, x25519PubKey []byte, publicName string) ([]byte, error) {
	if len(x25519PubKey) != 32 {
		return nil, fmt.Errorf("expected 32-byte x25519 public key, got %d", len(x25519PubKey))
	}

	// ECHConfigContents:
	//   HpkeKeyConfig:
	//     uint8  config_id
	//     uint16 kem_id (0x0020)
	//     opaque public_key<1..2^16-1> (2-byte len + 32 bytes)
	//     HpkeSymmetricCipherSuite cipher_suites<4..2^16-4> (2-byte len + 3*4 bytes)
	//   uint8  maximum_name_length (64)
	//   opaque public_name<1..255> (1-byte len + bytes)
	//   Extension extensions<0..2^16-1> (2-byte len = 0)
	contents := make([]byte, 0, 64+len(publicName))
	contents = append(contents, configID)
	contents = binary.BigEndian.AppendUint16(contents, hpkeKEMX25519)
	contents = binary.BigEndian.AppendUint16(contents, uint16(len(x25519PubKey)))
	contents = append(contents, x25519PubKey...)

	// 3 standard HPKE symmetric cipher suites (HKDF-SHA256 + AES-128-GCM / AES-256-GCM / ChaCha20Poly1305).
	contents = binary.BigEndian.AppendUint16(contents, 12)
	contents = binary.BigEndian.AppendUint16(contents, hpkeKDFHKDFSHA256)
	contents = binary.BigEndian.AppendUint16(contents, hpkeAEADAES128GCM)
	contents = binary.BigEndian.AppendUint16(contents, hpkeKDFHKDFSHA256)
	contents = binary.BigEndian.AppendUint16(contents, hpkeAEADAES256GCM)
	contents = binary.BigEndian.AppendUint16(contents, hpkeKDFHKDFSHA256)
	contents = binary.BigEndian.AppendUint16(contents, hpkeAEADChaCha20)

	// maximum_name_length
	contents = append(contents, 64)
	// public_name
	contents = append(contents, byte(len(publicName)))
	contents = append(contents, []byte(publicName)...)
	// extensions (empty)
	contents = binary.BigEndian.AppendUint16(contents, 0)

	// Single ECHConfig = version (2B) + length (2B) + contents
	echConfig := make([]byte, 0, 4+len(contents))
	echConfig = binary.BigEndian.AppendUint16(echConfig, echVersionDraft13)
	echConfig = binary.BigEndian.AppendUint16(echConfig, uint16(len(contents)))
	echConfig = append(echConfig, contents...)

	// ECHConfigList = total length (2B) + ECHConfig
	list := make([]byte, 0, 2+len(echConfig))
	list = binary.BigEndian.AppendUint16(list, uint16(len(echConfig)))
	list = append(list, echConfig...)
	return list, nil
}
