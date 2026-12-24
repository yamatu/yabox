package migrate

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
)

const (
	// ArchiveFormat identifies the deterministic gzipped JSON Lines snapshot format.
	ArchiveFormat  = "yabox-jsonl-v1"
	ArchiveVersion = 1

	encryptedArchiveMagic = "YBXENC1\n"
	maskedSecretSentinel  = "***REDACTED***"

	// Gzip bomb & memory exhaustion safety ceilings for archive restoration.
	DefaultMaxArchiveCompressedBytes   int64 = 100 << 20 // 100 MiB compressed upload
	DefaultMaxArchiveDecompressedBytes int64 = 512 << 20 // 512 MiB decompressed JSONL stream
	DefaultMaxArchiveLineBytes         int   = 16 << 20  // 16 MiB per single JSONL record line
)

// ExportOptions configures Mode C portable .jsonl.gz archive export.
type ExportOptions struct {
	TablePrefix string   // defaults to model.TablePrefix ("v2_")
	MaskSecrets bool     // redact SMTP/gateway/bot/machine/session secrets for safe diagnostic sharing
	EncryptKey  string   // optional passphrase/key for AES-256-GCM envelope encryption
	Tables      []string // optional subset of logical table keys; empty exports all canonical tables
}

// ArchiveImportOptions configures Mode C portable .jsonl.gz archive restore.
type ArchiveImportOptions struct {
	TargetTablePrefix    string // defaults to model.TablePrefix ("v2_")
	DryRun               bool
	TruncateTarget       bool
	BatchSize            int
	EncryptKey           string // required only if the archive is AES-256-GCM encrypted
	SkipChecksum         bool   // allow importing archives without checksum trailer (default false)
	MaxCompressedBytes   int64  // defaults to DefaultMaxArchiveCompressedBytes (100 MiB)
	MaxDecompressedBytes int64  // defaults to DefaultMaxArchiveDecompressedBytes (512 MiB)
	MaxLineBytes         int    // defaults to DefaultMaxArchiveLineBytes (16 MiB)
}

// ArchiveManifest is written as line 1 of every .jsonl.gz snapshot archive.
type ArchiveManifest struct {
	Kind          string   `json:"kind"` // "manifest"
	Format        string   `json:"format"`
	Version       int      `json:"version"`
	ExportedAt    string   `json:"exported_at"`
	SourceDialect string   `json:"source_dialect"`
	TablePrefix   string   `json:"table_prefix"`
	SecretsMasked bool     `json:"secrets_masked"`
	TableOrder    []string `json:"table_order"`
}

// ArchiveRow is a single table record line inside a .jsonl.gz snapshot archive.
type ArchiveRow struct {
	Kind  string         `json:"kind"` // "row"
	Table string         `json:"table"`
	Data  map[string]any `json:"data"`
}

// ArchiveChecksum is written as the final trailer line of every .jsonl.gz snapshot archive.
type ArchiveChecksum struct {
	Kind          string            `json:"kind"` // "checksum"
	TableCounts   map[string]int64  `json:"table_counts"`
	TableSHA256   map[string]string `json:"table_sha256"`
	ArchiveSHA256 string            `json:"archive_sha256"`
}

// ExportReport summarizes a completed Mode C archive export.
type ExportReport struct {
	Format        string           `json:"format"`
	Version       int              `json:"version"`
	SourceDialect string           `json:"source_dialect"`
	SecretsMasked bool             `json:"secrets_masked"`
	Encrypted     bool             `json:"encrypted"`
	TableCounts   map[string]int64 `json:"table_counts"`
	TotalRows     int64            `json:"total_rows"`
	ArchiveSHA256 string           `json:"archive_sha256"`
	DurationMS    int64            `json:"duration_ms"`
}

// ExportArchive streams a deterministic gzipped JSON Lines snapshot (manifest header +
// ordered rows per table + cryptographic SHA-256 checksum trailer) from db into w.
// All raw columns (including bcrypt hashes, gateway configs, tokens, and exact timestamps)
// are preserved verbatim unless opts.MaskSecrets is true.
func ExportArchive(ctx context.Context, db *gorm.DB, w io.Writer, opts ExportOptions) (*ExportReport, error) {
	if db == nil {
		return nil, errors.New("database handle is nil")
	}
	if w == nil {
		return nil, errors.New("output writer is nil")
	}
	prefix := opts.TablePrefix
	if strings.TrimSpace(prefix) == "" {
		prefix = model.TablePrefix
	}
	prefix, err := normalizePrefix(prefix)
	if err != nil {
		return nil, err
	}

	started := time.Now()
	dialect := database.Dialect(db)
	selectedTables := filterCanonicalTables(opts.Tables)
	tableOrder := make([]string, 0, len(selectedTables))
	for _, td := range selectedTables {
		tableOrder = append(tableOrder, td.Key)
	}

	// If encryption key is provided, buffer compressed stream and wrap in AES-256-GCM envelope.
	var (
		encBuf  bytes.Buffer
		gzipDst io.Writer = w
	)
	if strings.TrimSpace(opts.EncryptKey) != "" {
		gzipDst = &encBuf
	}

	gz, err := gzip.NewWriterLevel(gzipDst, gzip.BestSpeed)
	if err != nil {
		return nil, fmt.Errorf("init gzip writer: %w", err)
	}
	gz.Name = "yabox-snapshot.jsonl"

	manifest := ArchiveManifest{
		Kind:          "manifest",
		Format:        ArchiveFormat,
		Version:       ArchiveVersion,
		ExportedAt:    time.Now().UTC().Format(time.RFC3339),
		SourceDialect: dialect,
		TablePrefix:   prefix,
		SecretsMasked: opts.MaskSecrets,
		TableOrder:    tableOrder,
	}
	if err := writeJSONLine(gz, manifest); err != nil {
		_ = gz.Close()
		return nil, fmt.Errorf("write manifest: %w", err)
	}

	migrator := db.WithContext(ctx).Migrator()
	tableCounts := make(map[string]int64, len(selectedTables))
	tableHashes := make(map[string]string, len(selectedTables))
	archiveHash := sha256.New()
	var totalRows int64

	for _, td := range selectedTables {
		physTbl := physicalTableName(prefix, td)
		if !migrator.HasTable(physTbl) {
			continue
		}
		rows, err := readTableOrdered(ctx, db, dialect, physTbl)
		if err != nil {
			_ = gz.Close()
			return nil, fmt.Errorf("export table %s: %w", physTbl, err)
		}

		tblHash := sha256.New()
		var cnt int64
		for _, rawRow := range rows {
			normRow := normalizeRowForArchive(td.Key, rawRow, opts.MaskSecrets)
			rec := ArchiveRow{
				Kind:  "row",
				Table: td.Key,
				Data:  normRow,
			}
			lineBytes, err := json.Marshal(rec)
			if err != nil {
				_ = gz.Close()
				return nil, fmt.Errorf("marshal row for %s: %w", td.Key, err)
			}
			lineBytes = append(lineBytes, '\n')
			if _, err := gz.Write(lineBytes); err != nil {
				_ = gz.Close()
				return nil, fmt.Errorf("write row for %s: %w", td.Key, err)
			}
			_, _ = tblHash.Write(lineBytes)
			_, _ = archiveHash.Write(lineBytes)
			cnt++
			totalRows++
		}
		tableCounts[td.Key] = cnt
		tableHashes[td.Key] = hex.EncodeToString(tblHash.Sum(nil))
	}

	archiveDigest := hex.EncodeToString(archiveHash.Sum(nil))
	trailer := ArchiveChecksum{
		Kind:          "checksum",
		TableCounts:   tableCounts,
		TableSHA256:   tableHashes,
		ArchiveSHA256: archiveDigest,
	}
	if err := writeJSONLine(gz, trailer); err != nil {
		_ = gz.Close()
		return nil, fmt.Errorf("write checksum trailer: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("finalize gzip stream: %w", err)
	}

	if strings.TrimSpace(opts.EncryptKey) != "" {
		encrypted, err := encryptAESGCM(encBuf.Bytes(), opts.EncryptKey)
		if err != nil {
			return nil, fmt.Errorf("encrypt archive: %w", err)
		}
		if _, err := w.Write(encrypted); err != nil {
			return nil, fmt.Errorf("write encrypted archive: %w", err)
		}
	}

	return &ExportReport{
		Format:        ArchiveFormat,
		Version:       ArchiveVersion,
		SourceDialect: dialect,
		SecretsMasked: opts.MaskSecrets,
		Encrypted:     strings.TrimSpace(opts.EncryptKey) != "",
		TableCounts:   tableCounts,
		TotalRows:     totalRows,
		ArchiveSHA256: archiveDigest,
		DurationMS:    time.Since(started).Milliseconds(),
	}, nil
}

// ImportArchive validates the manifest version and cryptographic checksums of a Mode C
// .jsonl.gz snapshot and restores it cleanly across any target DB dialect (SQLite <-> MySQL <-> Postgres).
// If checksum validation fails, the entire DB transaction is rolled back atomically.
func ImportArchive(ctx context.Context, db *gorm.DB, r io.Reader, opts ArchiveImportOptions) (*ImportReport, error) {
	if db == nil {
		return nil, errors.New("target database handle is nil")
	}
	if r == nil {
		return nil, errors.New("archive reader is nil")
	}

	dstPrefix := opts.TargetTablePrefix
	if strings.TrimSpace(dstPrefix) == "" {
		dstPrefix = model.TablePrefix
	}
	dstPrefix, err := normalizePrefix(dstPrefix)
	if err != nil {
		return nil, err
	}
	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = 1000
	}
	maxCompressed := opts.MaxCompressedBytes
	if maxCompressed <= 0 {
		maxCompressed = DefaultMaxArchiveCompressedBytes
	}
	maxDecompressed := opts.MaxDecompressedBytes
	if maxDecompressed <= 0 {
		maxDecompressed = DefaultMaxArchiveDecompressedBytes
	}
	maxLineBytes := opts.MaxLineBytes
	if maxLineBytes <= 0 {
		maxLineBytes = DefaultMaxArchiveLineBytes
	}

	started := time.Now()

	// Cap compressed input stream to prevent unbounded reads before gzip/AES processing.
	limitedCompressed := &boundedReader{r: r, limit: maxCompressed, errMsg: "archive compressed size exceeds safety limit"}

	// Peek header bytes to detect optional AES-256-GCM encryption envelope transparently.
	br := bufio.NewReaderSize(limitedCompressed, 64*1024)
	magicBytes, err := br.Peek(len(encryptedArchiveMagic))
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, fmt.Errorf("read archive header: %w", err)
	}

	var gzSource io.Reader = br
	if string(magicBytes) == encryptedArchiveMagic {
		if strings.TrimSpace(opts.EncryptKey) == "" {
			return nil, errors.New("archive is encrypted; EncryptKey is required")
		}
		rawEnc, err := io.ReadAll(br)
		if err != nil {
			return nil, fmt.Errorf("read encrypted archive: %w", err)
		}
		plain, err := decryptAESGCM(rawEnc, opts.EncryptKey)
		if err != nil {
			return nil, fmt.Errorf("decrypt archive: %w", err)
		}
		gzSource = bytes.NewReader(plain)
	}

	gz, err := gzip.NewReader(gzSource)
	if err != nil {
		return nil, fmt.Errorf("open gzip archive: %w", err)
	}
	defer func() { _ = gz.Close() }()

	// Gzip bomb protection: cap total decompressed bytes read from gz.
	boundedGZ := &boundedReader{r: gz, limit: maxDecompressed, errMsg: "archive decompressed size exceeds safety limit"}

	report := &ImportReport{
		DryRun:         opts.DryRun,
		TablesImported: map[string]int64{},
		Warnings:       []string{},
	}

	// Ensure target schema exists when not dry-run.
	if !opts.DryRun {
		saved := model.TablePrefix
		model.TablePrefix = dstPrefix
		migErr := database.Migrate(db.WithContext(ctx))
		model.TablePrefix = saved
		if migErr != nil {
			return nil, fmt.Errorf("migrate target schema: %w", migErr)
		}
	}

	dstDialect := database.Dialect(db)
	validTables := make(map[string]tableDef, len(canonicalTables))
	for _, td := range canonicalTables {
		validTables[td.Key] = td
	}

	// Process archive lines inside a single atomic transaction (or dry-run validator).
	execRestore := func(tx *gorm.DB) error {
		if tx != nil && opts.TruncateTarget {
			if err := truncateCanonicalTables(tx, dstDialect, dstPrefix); err != nil {
				return err
			}
		}

		reader := bufio.NewReaderSize(boundedGZ, 256*1024)
		var (
			manifest       *ArchiveManifest
			checksumLine   *ArchiveChecksum
			currentTable   string
			pendingBatch   []map[string]any
			archiveHash    = sha256.New()
			tableHashes    = make(map[string]hash.Hash)
			tableCounts    = make(map[string]int64)
			lineNum        int64
		)

		flushBatch := func() error {
			if len(pendingBatch) == 0 || currentTable == "" {
				return nil
			}
			td := validTables[currentTable]
			dstTbl := physicalTableName(dstPrefix, td)
			if tx != nil {
				if err := insertCanonicalRows(tx, td.Key, dstTbl, pendingBatch, nil, batchSize, opts.TruncateTarget); err != nil {
					return fmt.Errorf("restore table %s: %w", dstTbl, err)
				}
			}
			report.TablesImported[dstTbl] += int64(len(pendingBatch))
			pendingBatch = pendingBatch[:0]
			return nil
		}

		for {
			rawLine, readErr := readBoundedLine(reader, maxLineBytes)
			if len(rawLine) > 0 {
				lineNum++
				trimmed := bytes.TrimSpace(rawLine)
				if len(trimmed) == 0 {
					if readErr == io.EOF {
						break
					}
					continue
				}

				var probe struct {
					Kind string `json:"kind"`
				}
				if err := json.Unmarshal(trimmed, &probe); err != nil {
					return fmt.Errorf("line %d: malformed JSON: %w", lineNum, err)
				}

				switch probe.Kind {
				case "manifest":
					if lineNum != 1 {
						return fmt.Errorf("line %d: unexpected duplicate manifest header", lineNum)
					}
					var m ArchiveManifest
					if err := json.Unmarshal(trimmed, &m); err != nil {
						return fmt.Errorf("parse manifest: %w", err)
					}
					if m.Format != ArchiveFormat {
						return fmt.Errorf("unsupported archive format %q (expected %q)", m.Format, ArchiveFormat)
					}
					if m.Version != ArchiveVersion {
						return fmt.Errorf("unsupported archive version %d (expected %d)", m.Version, ArchiveVersion)
					}
					if m.SecretsMasked {
						report.Warnings = append(report.Warnings, "archive was exported with secrets masked; verify passwords, tokens, and payment credentials after restore")
					}
					manifest = &m

				case "row":
					if manifest == nil {
						return errors.New("archive missing manifest header on line 1")
					}
					if checksumLine != nil {
						return fmt.Errorf("line %d: unexpected data row after checksum trailer", lineNum)
					}
					var rec ArchiveRow
					dec := json.NewDecoder(bytes.NewReader(trimmed))
					dec.UseNumber()
					if err := dec.Decode(&rec); err != nil {
						return fmt.Errorf("line %d: parse row: %w", lineNum, err)
					}
					if _, ok := validTables[rec.Table]; !ok {
						report.Warnings = append(report.Warnings, fmt.Sprintf("skipped unknown archive table %q", rec.Table))
						break
					}

					// Hash exact line including trailing newline to match ExportArchive.
					lineForHash := rawLine
					if lineForHash[len(lineForHash)-1] != '\n' {
						lineForHash = append(append([]byte(nil), lineForHash...), '\n')
					}
					if tableHashes[rec.Table] == nil {
						tableHashes[rec.Table] = sha256.New()
					}
					_, _ = tableHashes[rec.Table].Write(lineForHash)
					_, _ = archiveHash.Write(lineForHash)
					tableCounts[rec.Table]++

					if currentTable != "" && currentTable != rec.Table {
						if err := flushBatch(); err != nil {
							return err
						}
					}
					currentTable = rec.Table
					pendingBatch = append(pendingBatch, rec.Data)
					if len(pendingBatch) >= batchSize {
						if err := flushBatch(); err != nil {
							return err
						}
					}

				case "checksum":
					if manifest == nil {
						return errors.New("archive missing manifest header")
					}
					if err := flushBatch(); err != nil {
						return err
					}
					var cs ArchiveChecksum
					if err := json.Unmarshal(trimmed, &cs); err != nil {
						return fmt.Errorf("parse checksum trailer: %w", err)
					}
					checksumLine = &cs

				default:
					return fmt.Errorf("line %d: unknown archive record kind %q", lineNum, probe.Kind)
				}
			}

			if readErr != nil {
				if errors.Is(readErr, io.EOF) {
					break
				}
				return fmt.Errorf("read archive stream: %w", readErr)
			}
		}

		if manifest == nil {
			return errors.New("empty archive: missing manifest header")
		}
		if err := flushBatch(); err != nil {
			return err
		}

		// Verify cryptographic checksum trailer.
		if !opts.SkipChecksum {
			if checksumLine == nil {
				return errors.New("archive integrity error: missing checksum trailer")
			}
			computedArchive := hex.EncodeToString(archiveHash.Sum(nil))
			if !strings.EqualFold(computedArchive, checksumLine.ArchiveSHA256) {
				return fmt.Errorf("archive checksum mismatch: computed=%s expected=%s", computedArchive, checksumLine.ArchiveSHA256)
			}
			for tbl, expectedCount := range checksumLine.TableCounts {
				gotCount := tableCounts[tbl]
				if gotCount != expectedCount {
					return fmt.Errorf("table %q row count mismatch: computed=%d expected=%d", tbl, gotCount, expectedCount)
				}
				expectedHash := checksumLine.TableSHA256[tbl]
				var gotHash string
				if h := tableHashes[tbl]; h != nil {
					gotHash = hex.EncodeToString(h.Sum(nil))
				} else {
					emptySum := sha256.Sum256(nil)
					gotHash = hex.EncodeToString(emptySum[:])
				}
				if expectedHash != "" && !strings.EqualFold(gotHash, expectedHash) {
					return fmt.Errorf("table %q SHA-256 mismatch: computed=%s expected=%s", tbl, gotHash, expectedHash)
				}
			}
		}

		if tx != nil && dstDialect == database.DialectPostgres {
			if err := resetPostgresSequences(tx, dstPrefix); err != nil {
				return err
			}
		}
		return nil
	}

	if opts.DryRun {
		err = execRestore(nil)
	} else {
		err = db.WithContext(ctx).Transaction(execRestore)
	}
	if err != nil {
		return report, err
	}

	report.DurationMS = time.Since(started).Milliseconds()
	return report, nil
}

func filterCanonicalTables(requested []string) []tableDef {
	if len(requested) == 0 {
		return canonicalTables
	}
	want := make(map[string]bool, len(requested))
	for _, r := range requested {
		want[strings.ToLower(strings.TrimSpace(r))] = true
	}
	out := make([]tableDef, 0, len(requested))
	for _, td := range canonicalTables {
		if want[td.Key] {
			out = append(out, td)
		}
	}
	return out
}

func writeJSONLine(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	_, err = w.Write(b)
	return err
}

var sqlTimestampColumns = map[string]map[string]bool{
	"user":                        {"last_online_at": true},
	"personal_access_tokens":      {"last_used_at": true, "expires_at": true, "created_at": true, "updated_at": true},
	"server":                      {"created_at": true, "updated_at": true},
	"server_machine":              {"created_at": true, "updated_at": true},
	"server_machine_load_history": {"created_at": true, "updated_at": true},
	"traffic_reset_logs":          {"reset_time": true, "created_at": true, "updated_at": true},
	"settings":                    {"created_at": true, "updated_at": true},
	"plugins":                     {"installed_at": true, "created_at": true, "updated_at": true},
	"subscribe_templates":         {"created_at": true, "updated_at": true},
	"mail_templates":              {"created_at": true, "updated_at": true},
}

func normalizeRowForArchive(tableKey string, row map[string]any, maskSecrets bool) map[string]any {
	// Normalize SQL TIMESTAMP/DATETIME columns (whether scanned as time.Time or naive string)
	// via FlexibleTime.Scan so naive DB wall-clock values (e.g. Xboard Asia/Shanghai) become
	// exact, unambiguous RFC3339 UTC instants across dialects and timezones.
	out := make(map[string]any, len(row))
	keys := make([]string, 0, len(row))
	for k := range row {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	tsCols := sqlTimestampColumns[tableKey]
	for _, k := range keys {
		v := row[k]
		if v == nil {
			out[k] = nil
			continue
		}
		if t, ok := v.(time.Time); ok {
			if t.IsZero() {
				out[k] = nil
			} else {
				out[k] = model.NormalizeDBTime(t).Format(time.RFC3339)
			}
			continue
		}
		if tsCols != nil && tsCols[k] {
			if ft := asFlexibleTimePtr(v); ft != nil && !ft.IsZero() {
				out[k] = ft.Time.UTC().Format(time.RFC3339)
				continue
			}
		}
		out[k] = v
	}

	if !maskSecrets {
		return out
	}

	// Apply targeted secret redaction when MaskSecrets == true.
	switch tableKey {
	case "user":
		if _, ok := out["password"]; ok {
			out["password"] = maskedSecretSentinel
		}
		if out["password_salt"] != nil {
			out["password_salt"] = maskedSecretSentinel
		}
		if _, ok := out["token"]; ok {
			out["token"] = maskedSecretSentinel
		}
	case "payment":
		if out["config"] != nil {
			out["config"] = `{"redacted":true}`
		}
	case "server_machine":
		if _, ok := out["token"]; ok {
			out["token"] = maskedSecretSentinel
		}
	case "personal_access_tokens":
		if _, ok := out["token"]; ok {
			out["token"] = maskedSecretSentinel
		}
	case "settings":
		name := strings.ToLower(strings.TrimSpace(asString(out["name"])))
		if isSecretSettingKey(name) && out["value"] != nil {
			out["value"] = maskedSecretSentinel
		}
	case "plugins":
		if out["config"] != nil {
			out["config"] = `{"redacted":true}`
		}
	}

	return out
}

func isSecretSettingKey(key string) bool {
	if key == "" {
		return false
	}
	for _, marker := range []string{"password", "secret", "token", "private_key", "api_key", "recaptcha_key"} {
		if strings.Contains(key, marker) {
			return true
		}
	}
	return false
}

func deriveAES256Key(passphrase string) []byte {
	sum := sha256.Sum256([]byte(passphrase))
	return sum[:]
}

func encryptAESGCM(plaintext []byte, passphrase string) ([]byte, error) {
	block, err := aes.NewCipher(deriveAES256Key(passphrase))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	ciphertext := gcm.Seal(nil, nonce, plaintext, []byte(encryptedArchiveMagic))
	out := make([]byte, 0, len(encryptedArchiveMagic)+len(nonce)+len(ciphertext))
	out = append(out, encryptedArchiveMagic...)
	out = append(out, nonce...)
	out = append(out, ciphertext...)
	return out, nil
}

func decryptAESGCM(blob []byte, passphrase string) ([]byte, error) {
	if !bytes.HasPrefix(blob, []byte(encryptedArchiveMagic)) {
		return nil, errors.New("invalid encrypted archive header")
	}
	payload := blob[len(encryptedArchiveMagic):]
	block, err := aes.NewCipher(deriveAES256Key(passphrase))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(payload) < gcm.NonceSize() {
		return nil, errors.New("truncated encrypted archive")
	}
	nonce := payload[:gcm.NonceSize()]
	ciphertext := payload[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ciphertext, []byte(encryptedArchiveMagic))
}

// boundedReader enforces a strict byte ceiling on an io.Reader (preventing gzip bombs and OOM).
type boundedReader struct {
	r      io.Reader
	limit  int64
	read   int64
	errMsg string
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.limit <= 0 {
		return b.r.Read(p)
	}
	remaining := b.limit - b.read
	if remaining < 0 {
		return 0, errors.New(b.errMsg)
	}
	// Read at most remaining+1 bytes so we can distinguish exact-limit EOF from overflow.
	maxRead := remaining + 1
	if int64(len(p)) > maxRead {
		p = p[:maxRead]
	}
	n, err := b.r.Read(p)
	b.read += int64(n)
	if b.read > b.limit {
		return 0, errors.New(b.errMsg)
	}
	return n, err
}

// readBoundedLine reads one newline-terminated line from br without allowing unbounded allocation.
func readBoundedLine(br *bufio.Reader, maxLen int) ([]byte, error) {
	if maxLen <= 0 {
		maxLen = DefaultMaxArchiveLineBytes
	}
	var out []byte
	for {
		frag, err := br.ReadSlice('\n')
		if len(out)+len(frag) > maxLen {
			return nil, errors.New("archive line exceeds maximum allowed length")
		}
		out = append(out, frag...)
		if err == nil {
			return out, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return out, err
	}
}
