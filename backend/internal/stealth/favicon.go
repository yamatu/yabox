package stealth

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"yabox/internal/config"
)

// FaviconHandler serves either an operator-provided custom favicon or a deterministic,
// deployment-unique SVG and binary ICO generated from SHA-256(stealth.favicon_seed).
// This eliminates Xboard's missing /favicon.ico 404 (MMH3 -1631962392) and V2Board's -1386627685.
type FaviconHandler struct {
	icoBytes       []byte
	icoContentType string
	icoETag        string

	svgBytes       []byte
	svgContentType string
	svgETag        string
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

	svg := generateUniqueSVG(seed)
	ico := generateUniqueICO(seed)

	h := &FaviconHandler{
		icoBytes:       ico,
		icoContentType: "image/x-icon",
		svgBytes:       svg,
		svgContentType: "image/svg+xml; charset=utf-8",
	}

	if customPath := strings.TrimSpace(cfg.Stealth.FaviconPath); customPath != "" {
		if data, err := os.ReadFile(customPath); err == nil && len(data) > 0 {
			ext := strings.ToLower(filepath.Ext(customPath))
			switch ext {
			case ".svg":
				h.svgBytes = data
				h.svgContentType = "image/svg+xml; charset=utf-8"
			case ".png":
				h.icoBytes = data
				h.icoContentType = "image/png"
				h.svgBytes = data
				h.svgContentType = "image/png"
			default:
				h.icoBytes = data
				h.icoContentType = "image/x-icon"
			}
		}
	}

	h.icoETag = computeETag(h.icoBytes)
	h.svgETag = computeETag(h.svgBytes)
	return h
}

// ICOBytes returns the raw bytes served for /favicon.ico.
func (f *FaviconHandler) ICOBytes() []byte {
	return append([]byte(nil), f.icoBytes...)
}

// SVGBytes returns the raw bytes served for /favicon.svg.
func (f *FaviconHandler) SVGBytes() []byte {
	return append([]byte(nil), f.svgBytes...)
}

// ServeICO handles GET /favicon.ico.
func (f *FaviconHandler) ServeICO(c *gin.Context) {
	serveCachedBytes(c, f.icoBytes, f.icoContentType, f.icoETag, "public, max-age=86400")
}

// ServeSVG handles GET /favicon.svg.
func (f *FaviconHandler) ServeSVG(c *gin.Context) {
	serveCachedBytes(c, f.svgBytes, f.svgContentType, f.svgETag, "public, max-age=86400")
}

func serveCachedBytes(c *gin.Context, data []byte, contentType, etag, cacheControl string) {
	c.Header("ETag", etag)
	c.Header("Cache-Control", cacheControl)
	if match := c.GetHeader("If-None-Match"); match != "" && match == etag {
		c.Status(http.StatusNotModified)
		return
	}
	c.Data(http.StatusOK, contentType, data)
}

func computeETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:12]) + `"`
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
	bits := binary.BigEndian.Uint32(sum[8:12])
	for row := 0; row < 5; row++ {
		for col := 0; col < 3; col++ {
			bitIdx := uint(row*3 + col)
			if (bits>>bitIdx)&1 == 0 {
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
	bits := binary.BigEndian.Uint32(sum[8:12])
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
		return (bits>>bitIdx)&1 == 1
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
