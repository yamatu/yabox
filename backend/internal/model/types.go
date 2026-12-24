package model

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	_ "time/tzdata"
)

// DefaultDBTimezone matches upstream Xboard's config/app.php ('timezone' => 'Asia/Shanghai')
// so timezone-naive SQL DATETIME/TIMESTAMP columns (notably v2_server.created_at for SS2022)
// decode to the exact same Unix epoch timestamps out of the box.
const DefaultDBTimezone = "Asia/Shanghai"

var dbLocation atomic.Pointer[time.Location]

func init() {
	loc, err := time.LoadLocation(DefaultDBTimezone)
	if err != nil {
		loc = time.FixedZone(DefaultDBTimezone, 8*3600)
	}
	dbLocation.Store(loc)
}

// DBLocation returns the configured timezone used for naive SQL DATETIME/TIMESTAMP columns.
func DBLocation() *time.Location {
	if loc := dbLocation.Load(); loc != nil {
		return loc
	}
	return time.UTC
}

// SetDBLocation sets the timezone used for encoding/decoding naive SQL DATETIME/TIMESTAMP values.
func SetDBLocation(loc *time.Location) {
	if loc == nil {
		return
	}
	dbLocation.Store(loc)
}

// NormalizeDBTime converts a time.Time returned by a SQL driver (such as glebarez/go-sqlite,
// go-sql-driver/mysql without loc=, or pgx TIMESTAMP WITHOUT TIME ZONE) into the exact UTC instant.
// Drivers parse timezone-naive DATETIME columns with Location == time.UTC; when DBLocation()
// is non-UTC (e.g. Xboard's Asia/Shanghai), the wall-clock components are reinterpreted in DBLocation().
func NormalizeDBTime(v time.Time) time.Time {
	if v.IsZero() {
		return time.Time{}
	}
	loc := DBLocation()
	if v.Location() == time.UTC && loc != nil && loc != time.UTC {
		return time.Date(
			v.Year(), v.Month(), v.Day(),
			v.Hour(), v.Minute(), v.Second(), v.Nanosecond(),
			loc,
		).UTC()
	}
	return v.UTC()
}

// TablePrefix controls the table name prefix for all v2_* tables.
// Defaults to "v2_" for seamless drop-in compatibility with existing Xboard databases.
var TablePrefix = "v2_"

// TableName returns TablePrefix + base.
func TableName(base string) string {
	return TablePrefix + base
}

// StringSlice scans/values JSON arrays of strings (e.g. tags, match rules, limit_period).
type StringSlice []string

func (StringSlice) GormDataType() string { return "string" }

func (s StringSlice) Value() (driver.Value, error) {
	if s == nil {
		return nil, nil
	}
	b, err := json.Marshal([]string(s))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (s *StringSlice) Scan(src any) error {
	if src == nil {
		*s = nil
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		*s = nil
		return nil
	}
	var direct []string
	if err := json.Unmarshal(raw, &direct); err == nil {
		*s = StringSlice(direct)
		return nil
	}
	var mixed []any
	if err := json.Unmarshal(raw, &mixed); err != nil {
		return fmt.Errorf("scan StringSlice: %w", err)
	}
	out := make([]string, 0, len(mixed))
	for _, v := range mixed {
		if v == nil {
			continue
		}
		out = append(out, scalarToString(v))
	}
	*s = StringSlice(out)
	return nil
}

// StringIDSlice scans BOTH JSON string arrays (["1","2"]) and integer arrays ([1,2]),
// and ALWAYS marshals as JSON string arrays (["1","2"]) to stay 100% compatible with
// Xboard's JSON_CONTAINS(group_ids, '"1"') queries.
type StringIDSlice []string

func (StringIDSlice) GormDataType() string { return "string" }

func (s StringIDSlice) Value() (driver.Value, error) {
	if s == nil {
		return nil, nil
	}
	b, err := json.Marshal([]string(s))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (s StringIDSlice) MarshalJSON() ([]byte, error) {
	if s == nil {
		return []byte("null"), nil
	}
	return json.Marshal([]string(s))
}

func (s *StringIDSlice) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*s = nil
		return nil
	}
	var direct []string
	if err := json.Unmarshal(trimmed, &direct); err == nil {
		*s = StringIDSlice(direct)
		return nil
	}
	var mixed []any
	if err := json.Unmarshal(trimmed, &mixed); err != nil {
		return err
	}
	out := make([]string, 0, len(mixed))
	for _, item := range mixed {
		if item == nil {
			continue
		}
		str := strings.TrimSpace(scalarToString(item))
		if str != "" {
			out = append(out, str)
		}
	}
	*s = StringIDSlice(out)
	return nil
}

func (s *StringIDSlice) Scan(src any) error {
	if src == nil {
		*s = nil
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		*s = nil
		return nil
	}
	return s.UnmarshalJSON(raw)
}

// ContainsID reports whether the slice contains the given numeric ID.
func (s StringIDSlice) ContainsID(id int64) bool {
	target := strconv.FormatInt(id, 10)
	for _, item := range s {
		if item == target {
			return true
		}
	}
	return false
}

// Int64s converts valid numeric string IDs into []int64.
func (s StringIDSlice) Int64s() []int64 {
	out := make([]int64, 0, len(s))
	for _, item := range s {
		if v, err := strconv.ParseInt(strings.TrimSpace(item), 10, 64); err == nil {
			out = append(out, v)
		}
	}
	return out
}

// Int64Slice scans both integer arrays ([1,2]) and string arrays (["1","2"])
// and marshals as integer arrays ([1,2]).
type Int64Slice []int64

func (Int64Slice) GormDataType() string { return "text" }

func (s Int64Slice) Value() (driver.Value, error) {
	if s == nil {
		return nil, nil
	}
	b, err := json.Marshal([]int64(s))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (s *Int64Slice) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*s = nil
		return nil
	}
	var direct []int64
	if err := json.Unmarshal(trimmed, &direct); err == nil {
		*s = Int64Slice(direct)
		return nil
	}
	var mixed []any
	if err := json.Unmarshal(trimmed, &mixed); err != nil {
		return err
	}
	out := make([]int64, 0, len(mixed))
	for _, item := range mixed {
		switch v := item.(type) {
		case float64:
			out = append(out, int64(v))
		case string:
			if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil {
				out = append(out, n)
			}
		}
	}
	*s = Int64Slice(out)
	return nil
}

func (s *Int64Slice) Scan(src any) error {
	if src == nil {
		*s = nil
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		*s = nil
		return nil
	}
	return s.UnmarshalJSON(raw)
}

// Contains reports whether id exists in the slice.
func (s Int64Slice) Contains(id int64) bool {
	for _, v := range s {
		if v == id {
			return true
		}
	}
	return false
}

// JSONMap stores arbitrary JSON objects cleanly across MySQL, PostgreSQL, and SQLite.
type JSONMap map[string]any

func (JSONMap) GormDataType() string { return "json" }

func (m JSONMap) Value() (driver.Value, error) {
	if m == nil {
		return nil, nil
	}
	b, err := json.Marshal(map[string]any(m))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (m *JSONMap) Scan(src any) error {
	if src == nil {
		*m = nil
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		*m = nil
		return nil
	}
	// Handle PHP empty array "[]" gracefully as an empty object.
	if bytes.Equal(raw, []byte("[]")) {
		*m = JSONMap{}
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("scan JSONMap: %w", err)
	}
	*m = JSONMap(out)
	return nil
}

// JSONArray stores arrays of JSON objects (e.g., custom_outbounds, custom_routes).
type JSONArray []map[string]any

func (JSONArray) GormDataType() string { return "json" }

func (a JSONArray) Value() (driver.Value, error) {
	if a == nil {
		return nil, nil
	}
	b, err := json.Marshal([]map[string]any(a))
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func (a *JSONArray) Scan(src any) error {
	if src == nil {
		*a = nil
		return nil
	}
	raw, err := toJSONBytes(src)
	if err != nil {
		return err
	}
	if len(raw) == 0 || string(raw) == "null" {
		*a = nil
		return nil
	}
	var out []map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("scan JSONArray: %w", err)
	}
	*a = JSONArray(out)
	return nil
}

// UnixTime represents a Unix epoch second integer that can also scan SQL timestamps safely.
type UnixTime int64

func (u UnixTime) Int64() int64 {
	return int64(u)
}

func (u UnixTime) Time() time.Time {
	if u == 0 {
		return time.Time{}
	}
	return time.Unix(int64(u), 0).UTC()
}

func (u UnixTime) Value() (driver.Value, error) {
	return int64(u), nil
}

func (u *UnixTime) Scan(src any) error {
	if src == nil {
		*u = 0
		return nil
	}
	switch v := src.(type) {
	case int64:
		*u = UnixTime(v)
		return nil
	case int:
		*u = UnixTime(v)
		return nil
	case uint64:
		*u = UnixTime(v)
		return nil
	case float64:
		*u = UnixTime(int64(v))
		return nil
	case time.Time:
		*u = UnixTime(NormalizeDBTime(v).Unix())
		return nil
	case []byte:
		return u.parseString(string(v))
	case string:
		return u.parseString(v)
	default:
		return fmt.Errorf("unsupported UnixTime scan type %T", src)
	}
}

func (u *UnixTime) parseString(s string) error {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || trimmed == "0000-00-00 00:00:00" {
		*u = 0
		return nil
	}
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		*u = UnixTime(n)
		return nil
	}
	t, err := parseFlexibleTimeString(trimmed)
	if err != nil {
		return err
	}
	*u = UnixTime(t.Unix())
	return nil
}

// FlexibleTime scans SQL TIMESTAMP/DATETIME values across MySQL, PostgreSQL, and SQLite
// (including SQLite text strings and Unix integers) and marshals to JSON as Unix epoch seconds.
type FlexibleTime struct {
	time.Time
}

// NewFlexibleTime creates a FlexibleTime in UTC.
func NewFlexibleTime(t time.Time) FlexibleTime {
	return FlexibleTime{Time: t.UTC()}
}

// NowFlexibleTimePtr returns a pointer to the current UTC time as *FlexibleTime.
func NowFlexibleTimePtr() *FlexibleTime {
	t := NewFlexibleTime(time.Now().UTC())
	return &t
}

// GormDataType hints GORM AutoMigrate to create a SQL TIMESTAMP column.
func (FlexibleTime) GormDataType() string {
	return "timestamp"
}

func (ft FlexibleTime) Value() (driver.Value, error) {
	if ft.Time.IsZero() {
		return nil, nil
	}
	// Store as timezone-naive SQL DATETIME wall-clock in DBLocation() (e.g. Asia/Shanghai),
	// staying 100% compatible with Xboard's Laravel/Carbon timestamps and rollback safety.
	return ft.Time.In(DBLocation()).Format("2006-01-02 15:04:05"), nil
}

func (ft *FlexibleTime) Scan(src any) error {
	if src == nil {
		ft.Time = time.Time{}
		return nil
	}
	switch v := src.(type) {
	case time.Time:
		ft.Time = NormalizeDBTime(v)
		return nil
	case int64:
		if v == 0 {
			ft.Time = time.Time{}
		} else {
			ft.Time = time.Unix(v, 0).UTC()
		}
		return nil
	case int:
		if v == 0 {
			ft.Time = time.Time{}
		} else {
			ft.Time = time.Unix(int64(v), 0).UTC()
		}
		return nil
	case float64:
		if v == 0 {
			ft.Time = time.Time{}
		} else {
			ft.Time = time.Unix(int64(v), 0).UTC()
		}
		return nil
	case []byte:
		t, err := parseFlexibleTimeString(string(v))
		if err != nil {
			return err
		}
		ft.Time = t
		return nil
	case string:
		t, err := parseFlexibleTimeString(v)
		if err != nil {
			return err
		}
		ft.Time = t
		return nil
	default:
		return fmt.Errorf("unsupported FlexibleTime scan type %T", src)
	}
}

func (ft FlexibleTime) MarshalJSON() ([]byte, error) {
	if ft.Time.IsZero() {
		return []byte("0"), nil
	}
	return []byte(strconv.FormatInt(ft.Time.Unix(), 10)), nil
}

func (ft *FlexibleTime) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == "0" {
		ft.Time = time.Time{}
		return nil
	}
	if n, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		ft.Time = time.Unix(n, 0).UTC()
		return nil
	}
	var str string
	if err := json.Unmarshal(data, &str); err == nil {
		t, err := parseFlexibleTimeString(str)
		if err != nil {
			return err
		}
		ft.Time = t
		return nil
	}
	return fmt.Errorf("unmarshal FlexibleTime: invalid value %s", trimmed)
}

var offsetTimeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02 15:04:05.999999999+00:00",
	"2006-01-02 15:04:05.999999999Z07:00",
	"2006-01-02 15:04:05.999999999 -0700 MST",
	"2006-01-02 15:04:05 -0700 MST",
	"2006-01-02 15:04:05-07:00",
	"2006-01-02 15:04:05Z07:00",
}

var naiveTimeLayouts = []string{
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
	"2006-01-02",
}

func parseFlexibleTimeString(raw string) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0000-00-00 00:00:00" || s == "0000-00-00" {
		return time.Time{}, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n == 0 {
			return time.Time{}, nil
		}
		return time.Unix(n, 0).UTC(), nil
	}
	for _, layout := range offsetTimeLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	loc := DBLocation()
	for _, layout := range naiveTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("cannot parse timestamp %q", raw)
}

func toJSONBytes(src any) ([]byte, error) {
	switch v := src.(type) {
	case []byte:
		return bytes.TrimSpace(v), nil
	case string:
		return bytes.TrimSpace([]byte(v)), nil
	default:
		return nil, fmt.Errorf("unsupported JSON column type %T", src)
	}
}

func scalarToString(v any) string {
	switch val := v.(type) {
	case string:
		return val
	case float64:
		if val == float64(int64(val)) {
			return strconv.FormatInt(int64(val), 10)
		}
		return strconv.FormatFloat(val, 'f', -1, 64)
	case int64:
		return strconv.FormatInt(val, 10)
	case int:
		return strconv.Itoa(val)
	case bool:
		return strconv.FormatBool(val)
	default:
		return fmt.Sprint(val)
	}
}
