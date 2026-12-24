package stealth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
)

const (
	// FaviconModeGenerated serves deterministic geometric SVG and ICO assets derived from a seed.
	FaviconModeGenerated = "generated"
	// FaviconModeCustom serves operator-uploaded custom SVG, PNG, or ICO bytes.
	FaviconModeCustom = "custom"

	// MaxCustomFaviconBytes limits uploaded custom favicon payloads to 512 KiB.
	MaxCustomFaviconBytes = 512 * 1024

	// Persistent v2_settings keys for live favicon state across restarts.
	SettingKeyFaviconMode = "stealth_favicon_mode"
	SettingKeyFaviconSeed = "stealth_favicon_seed"
	SettingKeyFaviconData = "stealth_favicon_data"
	SettingKeyFaviconMIME = "stealth_favicon_mime"

	defaultFaviconCacheControl = "public, max-age=300, must-revalidate"
)

var (
	pngMagic = []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

	svgOpenTagRE        = regexp.MustCompile(`(?i)<\s*svg(?:\s|>|/)`)
	svgCloseTagRE       = regexp.MustCompile(`(?i)</\s*svg\s*>`)
	svgForbiddenTagRE   = regexp.MustCompile(`(?i)<\s*(script|foreignobject|iframe|object|embed|applet|animate|animatemotion|animatetransform|set|use|style|a|handler|listener|image|feimage|meta|link|base|form|input|button|textarea|select|audio|video)\b`)
	svgEventHandlerRE   = regexp.MustCompile(`(?i)(?:^|[\s/"'])on[a-z]+\s*=`)
	svgDangerousProtoRE = regexp.MustCompile(`(?i)(?:javascript|vbscript|data)\s*:`)
	svgDataHTMLRE       = regexp.MustCompile(`(?i)data\s*:\s*(?:text/html|image/svg\+xml|application/)`)
	svgLocalFragmentRE  = regexp.MustCompile(`^#[A-Za-z0-9_.:-]+$`)
	svgStyleURLRE       = regexp.MustCompile(`(?i)url\s*\(\s*['"]?([^)'"]+)['"]?\s*\)`)

	// Strict allowlist of safe static geometric/presentation SVG tags.
	svgAllowedTags = map[string]bool{
		"svg":            true,
		"g":              true,
		"defs":           true,
		"title":          true,
		"desc":           true,
		"metadata":       true,
		"path":           true,
		"rect":           true,
		"circle":         true,
		"ellipse":        true,
		"line":           true,
		"polyline":       true,
		"polygon":        true,
		"lineargradient": true,
		"radialgradient": true,
		"stop":           true,
		"clippath":       true,
		"mask":           true,
		"pattern":        true,
		"symbol":         true,
		"filter":         true,
		"fegaussianblur": true,
		"feoffset":       true,
		"feblend":        true,
		"fecolormatrix":  true,
		"fedropshadow":   true,
		"feflood":        true,
		"fecomposite":    true,
		"femerge":        true,
		"femergenode":    true,
		"text":           true,
		"tspan":          true,
	}
)

// FaviconSettingReader abstracts reading persisted favicon settings from v2_settings.
type FaviconSettingReader interface {
	GetString(ctx context.Context, key, def string) string
}

// FaviconState describes the live favicon configuration and cache-busting metadata.
type FaviconState struct {
	Mode        string `json:"mode"`
	SeedSet     bool   `json:"seed_set"`
	Version     string `json:"version"`
	ETag        string `json:"etag"`
	ContentType string `json:"content_type"`
	IconHash    string `json:"icon_hash"`
	FaviconURL  string `json:"favicon_url"`
	ICOURL      string `json:"ico_url"`
}

// FaviconHandler serves either an operator-provided custom favicon or a deterministic,
// deployment-unique SVG and binary ICO generated from SHA-256(seed), with lock-protected
// live hot-reload and restart persistence via v2_settings.
// This eliminates Xboard's missing /favicon.ico 404 (MMH3 -1631962392) and V2Board's -1386627685.
type FaviconHandler struct {
	mu          sync.RWMutex
	defaultSeed string

	mode string
	seed string

	icoBytes       []byte
	icoContentType string
	icoETag        string

	svgBytes       []byte
	svgContentType string
	svgETag        string

	customBytes []byte
	customMIME  string

	etag     string
	version  string
	iconHash string
}

// NewFaviconHandler initializes the per-instance favicon assets.
func NewFaviconHandler(cfg *config.Config) *FaviconHandler {
	if cfg == nil {
		cfg = config.Default()
	}

	seed := strings.TrimSpace(cfg.Stealth.FaviconSeed)
	if seed == "" {
		seed = "default-portal-seed"
	}

	h := &FaviconHandler{
		defaultSeed:    seed,
		mode:           FaviconModeGenerated,
		seed:           seed,
		icoBytes:       generateUniqueICO(seed),
		icoContentType: "image/x-icon",
		svgBytes:       generateUniqueSVG(seed),
		svgContentType: "image/svg+xml; charset=utf-8",
	}
	h.recomputeLocked()

	if customPath := strings.TrimSpace(cfg.Stealth.FaviconPath); customPath != "" {
		if data, err := os.ReadFile(customPath); err == nil && len(data) > 0 {
			_ = h.SetCustom(data, MimeFromExtension(filepath.Ext(customPath)))
		}
	}

	return h
}

// GenerateFaviconSeed returns a cryptographically random 32-hex seed string.
func GenerateFaviconSeed() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		sum := sha256.Sum256([]byte(fmt.Sprintf("fallback-%p", &b)))
		return hex.EncodeToString(sum[:16])
	}
	return hex.EncodeToString(b[:])
}

// MimeFromExtension maps supported favicon file extensions to canonical MIME hints.
func MimeFromExtension(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	default:
		return ""
	}
}

// DecodeBase64Favicon decodes raw standard/URL base64 or a `data:<mime>;base64,<data>` URI.
func DecodeBase64Favicon(raw string) ([]byte, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, "", errors.New("favicon data is empty")
	}
	var mimeHint string
	if strings.HasPrefix(strings.ToLower(s), "data:") {
		comma := strings.IndexByte(s, ',')
		if comma < 0 {
			return nil, "", errors.New("invalid favicon data URI")
		}
		header := s[5:comma]
		if !strings.Contains(strings.ToLower(header), ";base64") {
			return nil, "", errors.New("favicon data URI must be base64-encoded")
		}
		mimeHint = strings.TrimSpace(strings.Split(header, ";")[0])
		s = strings.TrimSpace(s[comma+1:])
	}
	// Strip whitespace/newlines that may appear in formatted base64.
	s = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			return -1
		}
		return r
	}, s)
	if len(s) > ((MaxCustomFaviconBytes*4)/3)+16 {
		return nil, "", errors.New("favicon file exceeds 512KB limit")
	}
	decoded, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(s)
		if err != nil {
			decoded, err = base64.URLEncoding.DecodeString(s)
			if err != nil {
				return nil, "", errors.New("invalid base64 favicon data")
			}
		}
	}
	return decoded, mimeHint, nil
}

// ValidateCustomFavicon validates size (<= 512KB), magic bytes / SVG structure, and SVG safety
// (rejecting <script>, active tags, inline event handlers, and javascript:/vbscript: URIs).
// Returns the canonical Content-Type to serve for the validated bytes.
func ValidateCustomFavicon(data []byte, mimeHint string) (string, error) {
	if len(data) == 0 {
		return "", errors.New("favicon file is empty")
	}
	if len(data) > MaxCustomFaviconBytes {
		return "", errors.New("favicon file exceeds 512KB limit")
	}

	hint := strings.ToLower(strings.TrimSpace(strings.Split(mimeHint, ";")[0]))
	if hint != "" && hint != "application/octet-stream" && hint != "binary/octet-stream" {
		switch hint {
		case "image/png", "image/x-icon", "image/vnd.microsoft.icon", "image/ico", "image/icon", "image/svg+xml", "text/xml", "application/xml":
		default:
			return "", fmt.Errorf("unsupported favicon content type %q (allowed: .svg, .png, .ico)", hint)
		}
	}

	// 1. PNG magic signature: \x89PNG\r\n\x1a\n
	if len(data) >= len(pngMagic) && bytes.Equal(data[:len(pngMagic)], pngMagic) {
		if hint == "image/svg+xml" {
			return "", errors.New("favicon content does not match declared SVG content type")
		}
		return "image/png", nil
	}

	// 2. ICO magic header: reserved=0, type=1, count>=1, at least one 16-byte ICONDIRENTRY
	if len(data) >= 22 &&
		binary.LittleEndian.Uint16(data[0:2]) == 0 &&
		binary.LittleEndian.Uint16(data[2:4]) == 1 &&
		binary.LittleEndian.Uint16(data[4:6]) >= 1 {
		if hint == "image/svg+xml" || hint == "image/png" {
			return "", errors.New("favicon content does not match declared content type")
		}
		return "image/x-icon", nil
	}

	// 3. SVG document validation + strict XSS sanitization check
	if isValidSVGPayload(data) {
		if hint == "image/png" || hint == "image/x-icon" || hint == "image/vnd.microsoft.icon" {
			return "", errors.New("favicon content does not match declared binary image type")
		}
		if err := validateSafeSVG(data); err != nil {
			return "", err
		}
		return "image/svg+xml; charset=utf-8", nil
	}

	return "", errors.New("unsupported or invalid favicon format (allowed: .svg, .png, .ico)")
}

func isValidSVGPayload(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	if len(trimmed) < 10 || trimmed[0] != '<' {
		return false
	}
	if !svgOpenTagRE.Match(trimmed) {
		return false
	}
	// Require closing </svg> or self-closing <svg .../>
	return svgCloseTagRE.Match(trimmed) || bytes.Contains(trimmed, []byte("/>"))
}

func validateSafeSVG(data []byte) error {
	if bytes.IndexByte(data, 0) >= 0 {
		return errors.New("uploaded SVG contains null bytes")
	}
	// Fast regex defense-in-depth before XML tokenization.
	if svgForbiddenTagRE.Match(data) {
		return errors.New("uploaded SVG contains disallowed active tags (such as <script>, <animate>, <set>, <use>, or <style>)")
	}
	if svgEventHandlerRE.Match(data) {
		return errors.New("uploaded SVG contains disallowed inline event handlers")
	}
	if svgDangerousProtoRE.Match(data) || svgDataHTMLRE.Match(data) {
		return errors.New("uploaded SVG contains disallowed URI scheme")
	}

	// Strict XML tokenizer pass defeats XML entity encoding (e.g. &#x6a;avascript:),
	// <!ENTITY>/<!DOCTYPE> XXE/Billion-Laughs, <?xml-stylesheet?> XSLT XSS, CDATA smuggling,
	// and whitespace/case obfuscation tricks.
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.Entity = map[string]string{} // disable custom entity expansion

	sawRoot := false
	elemCount := 0
	const maxSVGElements = 4096

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("uploaded SVG is not valid XML: %v", err)
		}

		switch t := tok.(type) {
		case xml.Directive:
			// Block <!DOCTYPE ...>, <!ENTITY ...>, <!ELEMENT ...>, etc.
			return errors.New("uploaded SVG contains disallowed XML directive (DOCTYPE/ENTITY)")
		case xml.ProcInst:
			// Allow ONLY standard <?xml ...?> prolog; block <?xml-stylesheet ...?> etc.
			if !strings.EqualFold(strings.TrimSpace(t.Target), "xml") {
				return errors.New("uploaded SVG contains disallowed XML processing instruction")
			}
		case xml.StartElement:
			elemCount++
			if elemCount > maxSVGElements {
				return errors.New("uploaded SVG exceeds maximum element count")
			}
			tag := strings.ToLower(strings.TrimSpace(t.Name.Local))
			if !sawRoot {
				if tag != "svg" {
					return errors.New("uploaded SVG root element must be <svg>")
				}
				sawRoot = true
			}
			if !svgAllowedTags[tag] {
				return fmt.Errorf("uploaded SVG contains disallowed tag <%s>", tag)
			}
			for _, attr := range t.Attr {
				if err := validateSafeSVGAttr(attr); err != nil {
					return err
				}
			}
		}
	}
	if !sawRoot {
		return errors.New("uploaded SVG missing root <svg> element")
	}
	return nil
}

func validateSafeSVGAttr(attr xml.Attr) error {
	local := strings.ToLower(strings.TrimSpace(attr.Name.Local))
	space := strings.ToLower(strings.TrimSpace(attr.Name.Space))
	val := strings.TrimSpace(attr.Value)

	// Normalize value by stripping ASCII whitespace & control characters to defeat
	// obfuscation like "java\tscript:" or "&#x09;javascript:".
	compact := strings.ToLower(strings.Map(func(r rune) rune {
		if r <= 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, val))

	// Block all inline event handler attributes (onload, onerror, onbegin, etc.).
	if strings.HasPrefix(local, "on") {
		return fmt.Errorf("uploaded SVG contains disallowed event attribute %q", local)
	}

	// Block dangerous schemes / CSS script expressions in any attribute value.
	for _, forbidden := range []string{"javascript:", "vbscript:", "data:", "expression(", "@import", "behavior:", "-moz-binding"} {
		if strings.Contains(compact, forbidden) {
			return errors.New("uploaded SVG contains disallowed URI or active expression")
		}
	}

	// Block external references on href / xlink:href / src / action / formaction / codebase.
	// Allow only safe local fragment identifiers (#id) on href for gradient/clip references.
	if local == "href" || local == "src" || local == "action" || local == "formaction" || local == "codebase" || strings.Contains(space, "xlink") {
		if local == "href" && svgLocalFragmentRE.MatchString(val) {
			return nil
		}
		return fmt.Errorf("uploaded SVG contains disallowed reference attribute %q", local)
	}

	// Inspect inline style url(...) references: allow ONLY local url(#id) references.
	if local == "style" || strings.Contains(compact, "url(") {
		matches := svgStyleURLRE.FindAllStringSubmatch(val, -1)
		for _, m := range matches {
			if len(m) >= 2 && !svgLocalFragmentRE.MatchString(strings.TrimSpace(m[1])) {
				return errors.New("uploaded SVG contains disallowed external url() reference")
			}
		}
	}
	return nil
}

// RegenerateSeed immediately switches to generated mode with newSeed (generating a fresh
// cryptographically random 32-hex seed if newSeed is blank) and updates all live assets in memory.
func (f *FaviconHandler) RegenerateSeed(newSeed string) FaviconState {
	f.mu.Lock()
	defer f.mu.Unlock()

	seed := strings.TrimSpace(newSeed)
	if seed == "" {
		seed = GenerateFaviconSeed()
		if seed == f.seed {
			seed = GenerateFaviconSeed()
		}
	}

	f.mode = FaviconModeGenerated
	f.seed = seed
	f.customBytes = nil
	f.customMIME = ""
	f.svgBytes = generateUniqueSVG(seed)
	f.svgContentType = "image/svg+xml; charset=utf-8"
	f.icoBytes = generateUniqueICO(seed)
	f.icoContentType = "image/x-icon"
	f.recomputeLocked()
	return f.stateLocked()
}

// SetCustom validates and activates an uploaded custom favicon (.svg, .png, .ico) immediately
// in memory, serving it with its real Content-Type on both /favicon.svg and /favicon.ico.
func (f *FaviconHandler) SetCustom(data []byte, mimeType string) error {
	normalizedMIME, err := ValidateCustomFavicon(data, mimeType)
	if err != nil {
		return err
	}

	copied := append([]byte(nil), data...)

	f.mu.Lock()
	defer f.mu.Unlock()

	f.mode = FaviconModeCustom
	f.customBytes = copied
	f.customMIME = normalizedMIME
	f.recomputeLocked()
	return nil
}

// ResetToGenerated switches back from custom mode to deterministic generated mode cleanly.
// When seed is blank, it reuses the current/persisted seed or falls back to the configured default seed.
func (f *FaviconHandler) ResetToGenerated(seed string) FaviconState {
	f.mu.Lock()
	defer f.mu.Unlock()

	target := strings.TrimSpace(seed)
	if target == "" {
		target = strings.TrimSpace(f.seed)
	}
	if target == "" {
		target = strings.TrimSpace(f.defaultSeed)
	}
	if target == "" {
		target = "default-portal-seed"
	}

	f.mode = FaviconModeGenerated
	f.seed = target
	f.customBytes = nil
	f.customMIME = ""
	f.svgBytes = generateUniqueSVG(target)
	f.svgContentType = "image/svg+xml; charset=utf-8"
	f.icoBytes = generateUniqueICO(target)
	f.icoContentType = "image/x-icon"
	f.recomputeLocked()
	return f.stateLocked()
}

// State returns a thread-safe snapshot of the current live favicon metadata.
func (f *FaviconHandler) State() FaviconState {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.stateLocked()
}

// Seed returns the active deterministic seed (retained even while custom mode is active).
func (f *FaviconHandler) Seed() string {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.seed
}

// LoadFromSettings restores persisted favicon mode, seed, or custom icon data from v2_settings
// so regenerated seeds and custom uploads survive server restarts.
func (f *FaviconHandler) LoadFromSettings(ctx context.Context, reader FaviconSettingReader) error {
	if f == nil || reader == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	mode := strings.ToLower(strings.TrimSpace(reader.GetString(ctx, SettingKeyFaviconMode, "")))
	seed := strings.TrimSpace(reader.GetString(ctx, SettingKeyFaviconSeed, ""))
	rawData := strings.TrimSpace(reader.GetString(ctx, SettingKeyFaviconData, ""))
	rawMIME := strings.TrimSpace(reader.GetString(ctx, SettingKeyFaviconMIME, ""))

	if seed != "" {
		f.mu.Lock()
		f.seed = seed
		if mode != FaviconModeCustom && f.mode != FaviconModeCustom {
			f.svgBytes = generateUniqueSVG(seed)
			f.svgContentType = "image/svg+xml; charset=utf-8"
			f.icoBytes = generateUniqueICO(seed)
			f.icoContentType = "image/x-icon"
			f.recomputeLocked()
		}
		f.mu.Unlock()
	}

	if mode == FaviconModeCustom {
		if rawData == "" {
			return nil
		}
		decoded, uriMIME, err := DecodeBase64Favicon(rawData)
		if err != nil {
			return fmt.Errorf("decode persisted custom favicon: %w", err)
		}
		mimeHint := rawMIME
		if mimeHint == "" {
			mimeHint = uriMIME
		}
		if err := f.SetCustom(decoded, mimeHint); err != nil {
			return fmt.Errorf("load persisted custom favicon: %w", err)
		}
		return nil
	}

	if mode == FaviconModeGenerated || mode == "seeded" {
		if seed != "" {
			f.RegenerateSeed(seed)
		} else {
			f.ResetToGenerated("")
		}
	}

	return nil
}

// ICOBytes returns a copy of the raw bytes currently served for /favicon.ico.
func (f *FaviconHandler) ICOBytes() []byte {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return append([]byte(nil), f.icoBytes...)
}

// SVGBytes returns a copy of the raw bytes currently served for /favicon.svg.
func (f *FaviconHandler) SVGBytes() []byte {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return append([]byte(nil), f.svgBytes...)
}

// ServeICO handles GET/HEAD /favicon.ico.
func (f *FaviconHandler) ServeICO(c *gin.Context) {
	f.mu.RLock()
	data := append([]byte(nil), f.icoBytes...)
	ct := f.icoContentType
	etag := f.icoETag
	version := f.version
	f.mu.RUnlock()

	serveCachedBytes(c, data, ct, etag, faviconCacheControl(c.Query("v"), version))
}

// ServeSVG handles GET/HEAD /favicon.svg.
func (f *FaviconHandler) ServeSVG(c *gin.Context) {
	f.mu.RLock()
	data := append([]byte(nil), f.svgBytes...)
	ct := f.svgContentType
	etag := f.svgETag
	version := f.version
	f.mu.RUnlock()

	serveCachedBytes(c, data, ct, etag, faviconCacheControl(c.Query("v"), version))
}

func faviconCacheControl(queryVersion, liveVersion string) string {
	if v := strings.TrimSpace(queryVersion); v != "" && v != liveVersion {
		return "no-cache"
	}
	return defaultFaviconCacheControl
}

func (f *FaviconHandler) recomputeLocked() {
	if f.mode == FaviconModeCustom && len(f.customBytes) > 0 && f.customMIME != "" {
		f.svgBytes = append([]byte(nil), f.customBytes...)
		f.svgContentType = f.customMIME
		f.icoBytes = append([]byte(nil), f.customBytes...)
		f.icoContentType = f.customMIME
		f.svgETag = computeETag(f.svgBytes)
		f.icoETag = f.svgETag
		f.etag = f.svgETag
		f.version = computeVersion(f.customBytes)
		f.iconHash = ComputeIconHash(f.customBytes)
		return
	}

	f.mode = FaviconModeGenerated
	f.svgETag = computeETag(f.svgBytes)
	f.icoETag = computeETag(f.icoBytes)
	f.etag = f.svgETag
	f.version = computeVersion(f.svgBytes)
	f.iconHash = ComputeIconHash(f.icoBytes)
}

func (f *FaviconHandler) stateLocked() FaviconState {
	ct := f.svgContentType
	if f.mode == FaviconModeCustom && f.customMIME != "" {
		ct = f.customMIME
	}
	return FaviconState{
		Mode:        f.mode,
		SeedSet:     strings.TrimSpace(f.seed) != "",
		Version:     f.version,
		ETag:        f.etag,
		ContentType: ct,
		IconHash:    f.iconHash,
		FaviconURL:  "/favicon.svg?v=" + f.version,
		ICOURL:      "/favicon.ico?v=" + f.version,
	}
}

func serveCachedBytes(c *gin.Context, data []byte, contentType, etag, cacheControl string) {
	c.Header("ETag", etag)
	c.Header("Cache-Control", cacheControl)
	if strings.Contains(strings.ToLower(contentType), "image/svg+xml") {
		c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	}
	if matchesETagHeader(c.GetHeader("If-None-Match"), etag) {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, contentType, data)
}

func matchesETagHeader(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	trimmed := strings.TrimSpace(header)
	if trimmed == "*" {
		return true
	}
	normTarget := strings.TrimPrefix(etag, "W/")
	for _, part := range strings.Split(trimmed, ",") {
		cand := strings.TrimSpace(part)
		if cand == "" {
			continue
		}
		if cand == etag || strings.TrimPrefix(cand, "W/") == normTarget {
			return true
		}
	}
	return false
}

func computeETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
}

func computeVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// ComputeIconHash computes the standard Shodan/FOFA MurmurHash3 (x86_32, seed 0)
// over the RFC 2045 line-wrapped base64 encoding of the favicon bytes.
func ComputeIconHash(data []byte) string {
	if len(data) == 0 {
		return "0"
	}
	return strconv.FormatInt(int64(murmur3_32(encodeBase64RFC2045(data), 0)), 10)
}

func encodeBase64RFC2045(data []byte) []byte {
	raw := base64.StdEncoding.EncodeToString(data)
	if len(raw) == 0 {
		return nil
	}
	var buf bytes.Buffer
	buf.Grow(len(raw) + len(raw)/76 + 1)
	for i := 0; i < len(raw); i += 76 {
		end := i + 76
		if end > len(raw) {
			end = len(raw)
		}
		buf.WriteString(raw[i:end])
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

func murmur3_32(data []byte, seed uint32) int32 {
	const (
		c1 uint32 = 0xcc9e2d51
		c2 uint32 = 0x1b873593
	)
	h1 := seed
	nblocks := len(data) / 4

	for i := 0; i < nblocks; i++ {
		k1 := binary.LittleEndian.Uint32(data[i*4 : i*4+4])
		k1 *= c1
		k1 = bits.RotateLeft32(k1, 15)
		k1 *= c2

		h1 ^= k1
		h1 = bits.RotateLeft32(h1, 13)
		h1 = h1*5 + 0xe6546b64
	}

	tail := data[nblocks*4:]
	var k1 uint32
	switch len(tail) {
	case 3:
		k1 ^= uint32(tail[2]) << 16
		fallthrough
	case 2:
		k1 ^= uint32(tail[1]) << 8
		fallthrough
	case 1:
		k1 ^= uint32(tail[0])
		k1 *= c1
		k1 = bits.RotateLeft32(k1, 15)
		k1 *= c2
		h1 ^= k1
	}

	h1 ^= uint32(len(data))
	h1 ^= h1 >> 16
	h1 *= 0x85ebca6b
	h1 ^= h1 >> 13
	h1 *= 0xc2b2ae35
	h1 ^= h1 >> 16

	return int32(h1)
}

// generateUniqueSVG builds a clean, deterministic 32x32 geometric SVG icon from SHA-256(seed).
func generateUniqueSVG(seed string) []byte {
	sum := sha256.Sum256([]byte("yabox-svg:" + seed))

	// Derive a pleasant saturated background color and lighter foreground glyph color.
	bgR := 24 + (int(sum[0]) % 140)
	bgG := 32 + (int(sum[1]) % 140)
	bgB := 48 + (int(sum[2]) % 150)

	fgR := 210 + (int(sum[3]) % 45)
	fgG := 215 + (int(sum[4]) % 40)
	fgB := 220 + (int(sum[5]) % 35)

	bgHex := fmt.Sprintf("#%02x%02x%02x", bgR, bgG, bgB)
	fgHex := fmt.Sprintf("#%02x%02x%02x", fgR, fgG, fgB)
	radius := 4 + (int(sum[6]) % 8)

	var buf bytes.Buffer
	fmt.Fprintf(&buf, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="%d" fill="%s"/>`, radius, bgHex)

	// Build a horizontally symmetric 5x5 grid of 4x4 cells centered inside the 32x32 canvas (offset 6,6).
	bitsVal := binary.BigEndian.Uint32(sum[8:12])
	for row := 0; row < 5; row++ {
		for col := 0; col < 3; col++ {
			bitIdx := uint(row*3 + col)
			if (bitsVal>>bitIdx)&1 == 0 {
				continue
			}
			y := 6 + row*4
			x1 := 6 + col*4
			fmt.Fprintf(&buf, `<rect x="%d" y="%d" width="4" height="4" rx="1" fill="%s"/>`, x1, y, fgHex)
			if mirrorCol := 4 - col; mirrorCol != col {
				x2 := 6 + mirrorCol*4
				fmt.Fprintf(&buf, `<rect x="%d" y="%d" width="4" height="4" rx="1" fill="%s"/>`, x2, y, fgHex)
			}
		}
	}
	buf.WriteString(`</svg>`)
	return buf.Bytes()
}

// generateUniqueICO constructs a standards-compliant 16x16 32-bit BGRA Windows ICO file
// deterministically from SHA-256(seed).
func generateUniqueICO(seed string) []byte {
	sum := sha256.Sum256([]byte("yabox-ico:" + seed))

	bgR := byte(24 + (int(sum[0]) % 140))
	bgG := byte(32 + (int(sum[1]) % 140))
	bgB := byte(48 + (int(sum[2]) % 150))

	fgR := byte(215 + (int(sum[3]) % 40))
	fgG := byte(220 + (int(sum[4]) % 35))
	fgB := byte(225 + (int(sum[5]) % 30))

	const (
		width        = 16
		height       = 16
		bmpHeaderLen = 40
		xorSize      = width * height * 4 // 1024 bytes (BGRA)
		andRowBytes  = 4                  // 16 bits padded to 32-bit boundary
		andSize      = height * andRowBytes
		imageSize    = bmpHeaderLen + xorSize + andSize
	)

	var buf bytes.Buffer
	buf.Grow(6 + 16 + imageSize)

	// ICONDIR (6 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0)) // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // type: 1 = ICO
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1)) // count: 1 image

	// ICONDIRENTRY (16 bytes)
	buf.WriteByte(byte(width))
	buf.WriteByte(byte(height))
	buf.WriteByte(0)                                             // color palette count
	buf.WriteByte(0)                                             // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))       // planes
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))      // bits per pixel
	_ = binary.Write(&buf, binary.LittleEndian, uint32(imageSize))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(6+16)) // offset to DIB

	// BITMAPINFOHEADER (40 bytes)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(bmpHeaderLen))
	_ = binary.Write(&buf, binary.LittleEndian, int32(width))
	_ = binary.Write(&buf, binary.LittleEndian, int32(height*2)) // XOR + AND combined height
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))       // planes
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))      // bpp
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))       // BI_RGB
	_ = binary.Write(&buf, binary.LittleEndian, uint32(xorSize+andSize))
	_ = binary.Write(&buf, binary.LittleEndian, int32(0)) // X pixels/meter
	_ = binary.Write(&buf, binary.LittleEndian, int32(0)) // Y pixels/meter
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))

	// Build a deterministic symmetric 5x5 glyph inside a rounded 16x16 square.
	bitsVal := binary.BigEndian.Uint32(sum[8:12])
	isGlyph := func(x, y int) bool {
		if x < 3 || x > 12 || y < 3 || y > 12 {
			return false
		}
		gx := (x - 3) / 2 // 0..4
		gy := (y - 3) / 2 // 0..4
		if gx > 2 {
			gx = 4 - gx
		}
		bitIdx := uint(gy*3 + gx)
		return (bitsVal>>bitIdx)&1 == 1
	}

	// XOR pixel data (bottom-up rows, BGRA order).
	for y := height - 1; y >= 0; y-- {
		for x := 0; x < width; x++ {
			// Transparent 1px corners for a crisp rounded-square appearance.
			if (x == 0 || x == width-1) && (y == 0 || y == height-1) {
				buf.Write([]byte{0, 0, 0, 0})
				continue
			}
			if isGlyph(x, y) {
				buf.Write([]byte{fgB, fgG, fgR, 255})
			} else {
				buf.Write([]byte{bgB, bgG, bgR, 255})
			}
		}
	}

	// AND mask (all 0s; 32-bit alpha channel determines transparency).
	buf.Write(make([]byte, andSize))
	return buf.Bytes()
}
