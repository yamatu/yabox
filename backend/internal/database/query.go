package database

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

var (
	ErrInvalidFilterJSON  = errors.New("invalid filter JSON")
	ErrInvalidFilterField = errors.New("filter field is not allowlisted")
	ErrInvalidFilterOp    = errors.New("unsupported filter operator")
	ErrInvalidFilterValue = errors.New("invalid filter value")
	ErrInvalidSortField   = errors.New("sort field is not allowlisted")
	ErrInvalidSortDir     = errors.New("invalid sort direction")
)

// FilterRule matches API_SPEC.md §1.4:
// {"field":"...","op":"eq|neq|gt|gte|lt|lte|contains|in|null|notnull","value":...,"logic":"and|or"}
type FilterRule struct {
	Field string `json:"field"`
	Op    string `json:"op"`
	Value any    `json:"value"`
	Logic string `json:"logic,omitempty"` // "and" (default) | "or"
}

const (
	// DefaultPerPage is the standard default page size when callers omit per_page.
	DefaultPerPage = 20
	// DefaultMaxPerPage is the default upper bound for standard paginated queries.
	DefaultMaxPerPage = 1000
	// AdminMaxPerPage is the upper bound for Operator Console list queries (including per_page=all).
	AdminMaxPerPage = 5000
)

// PageParams holds parsed pagination, search, filter, and sort inputs.
type PageParams struct {
	Page    int
	PerPage int
	All     bool
	Query   string
	Sort    string
	Filters []FilterRule
}

// EffectiveMeta resolves the normalized (page, perPage) metadata to pass to resp.Paginated.
// When All is true and total fits within PerPage, perPage equals total so total_pages == 1.
func (p PageParams) EffectiveMeta(total int64) (int, int) {
	page := p.Page
	if page < 1 {
		page = 1
	}
	perPage := p.PerPage
	if perPage < 1 {
		perPage = DefaultPerPage
	}
	if p.All {
		page = 1
		if total > 0 && total < int64(perPage) {
			perPage = int(total)
		}
	}
	return page, perPage
}

// QueryConfig defines the strict per-endpoint SQL allowlists so arbitrary user-supplied
// column names can NEVER reach SQL ORDER BY or WHERE clauses.
type QueryConfig struct {
	AllowedFilters map[string]string // api field -> safe SQL column expression
	AllowedSorts   map[string]string // api field -> safe SQL column expression
	SearchColumns  []string          // safe SQL column names searched by `q`
	DefaultSort    string            // e.g. "id DESC"
	DefaultPerPage int               // defaults to DefaultPerPage (20)
	MaxPerPage     int               // defaults to DefaultMaxPerPage (1000)
}

// ParsePageParams extracts and validates standard pagination, search, sort, and filter query parameters.
// Supports per_page=all and per_page=0 to fetch all rows (capped at maxPerPage) on page 1.
func ParsePageParams(c *gin.Context, defaultPerPage, maxPerPage int) (PageParams, error) {
	if defaultPerPage <= 0 {
		defaultPerPage = DefaultPerPage
	}
	if maxPerPage <= 0 {
		maxPerPage = DefaultMaxPerPage
	}

	page := 1
	if raw := strings.TrimSpace(c.Query("page")); raw != "" {
		if p, err := strconv.Atoi(raw); err == nil && p > 0 {
			page = p
		}
	}

	perPage := defaultPerPage
	all := false
	if raw := strings.ToLower(strings.TrimSpace(c.Query("per_page"))); raw != "" {
		if raw == "all" || raw == "0" {
			all = true
			page = 1
			perPage = maxPerPage
		} else if pp, err := strconv.Atoi(raw); err == nil && pp > 0 {
			perPage = pp
		}
	}
	if perPage > maxPerPage {
		perPage = maxPerPage
	}

	params := PageParams{
		Page:    page,
		PerPage: perPage,
		All:     all,
		Query:   strings.TrimSpace(c.Query("q")),
		Sort:    strings.TrimSpace(c.Query("sort")),
	}

	if rawFilter := strings.TrimSpace(c.Query("filter")); rawFilter != "" {
		var rules []FilterRule
		if err := json.Unmarshal([]byte(rawFilter), &rules); err != nil {
			return PageParams{}, fmt.Errorf("%w: %v", ErrInvalidFilterJSON, err)
		}
		params.Filters = rules
	}

	return params, nil
}

// ApplyFilters validates every filter field against allowed and applies safe parameterized predicates.
// Rejects any non-allowlisted field or unknown operator.
func ApplyFilters(db *gorm.DB, filters []FilterRule, allowed map[string]string) (*gorm.DB, error) {
	if len(filters) == 0 {
		return db, nil
	}

	group := db.Session(&gorm.Session{NewDB: true})
	applied := 0

	for _, rule := range filters {
		col, ok := allowed[rule.Field]
		if !ok || strings.TrimSpace(col) == "" {
			return nil, fmt.Errorf("%w: %q", ErrInvalidFilterField, rule.Field)
		}

		op := strings.ToLower(strings.TrimSpace(rule.Op))
		logic := strings.ToLower(strings.TrimSpace(rule.Logic))
		if logic == "" {
			logic = "and"
		}
		if logic != "and" && logic != "or" {
			return nil, fmt.Errorf("%w: invalid logic %q", ErrInvalidFilterOp, rule.Logic)
		}

		expr, args, err := buildFilterPredicate(db, col, op, rule.Value)
		if err != nil {
			return nil, err
		}

		if applied > 0 && logic == "or" {
			group = group.Or(expr, args...)
		} else {
			group = group.Where(expr, args...)
		}
		applied++
	}

	if applied == 0 {
		return db, nil
	}
	return db.Where(group), nil
}

// ApplySort parses "field:asc,field2:desc" against the strict allowed column map.
// Rejects any field not in allowed or any direction other than asc/desc.
func ApplySort(db *gorm.DB, sortExpr string, allowed map[string]string, defaultSort string) (*gorm.DB, error) {
	trimmed := strings.TrimSpace(sortExpr)
	if trimmed == "" {
		if strings.TrimSpace(defaultSort) != "" {
			return db.Order(defaultSort), nil
		}
		return db, nil
	}

	parts := strings.Split(trimmed, ",")
	orderClauses := make([]string, 0, len(parts)+1)
	sortedByID := false

	for _, rawPart := range parts {
		part := strings.TrimSpace(rawPart)
		if part == "" {
			continue
		}
		field := part
		dir := "ASC"
		if idx := strings.IndexByte(part, ':'); idx >= 0 {
			field = strings.TrimSpace(part[:idx])
			rawDir := strings.ToLower(strings.TrimSpace(part[idx+1:]))
			switch rawDir {
			case "asc", "":
				dir = "ASC"
			case "desc":
				dir = "DESC"
			default:
				return nil, fmt.Errorf("%w: %q", ErrInvalidSortDir, rawDir)
			}
		}

		col, ok := allowed[field]
		if !ok || strings.TrimSpace(col) == "" {
			return nil, fmt.Errorf("%w: %q", ErrInvalidSortField, field)
		}
		if field == "id" {
			sortedByID = true
		}
		orderClauses = append(orderClauses, col+" "+dir)
	}

	if len(orderClauses) == 0 {
		if strings.TrimSpace(defaultSort) != "" {
			return db.Order(defaultSort), nil
		}
		return db, nil
	}
	// Deterministic tie-breaker on primary key `id` prevents duplicate/skipped rows across pages
	// when sorting on non-unique columns (e.g., created_at, balance, plan_id, expired_at).
	if !sortedByID {
		if idCol, ok := allowed["id"]; ok && strings.TrimSpace(idCol) != "" {
			tieDir := "DESC"
			if strings.Contains(strings.ToUpper(defaultSort), "ID ASC") {
				tieDir = "ASC"
			}
			orderClauses = append(orderClauses, idCol+" "+tieDir)
		}
	}
	return db.Order(strings.Join(orderClauses, ", ")), nil
}

// ApplySearch applies a grouped case-insensitive substring search across allowlisted columns.
func ApplySearch(db *gorm.DB, query string, columns []string) *gorm.DB {
	q := strings.TrimSpace(query)
	if q == "" || len(columns) == 0 {
		return db
	}
	pattern := "%" + escapeLike(q) + "%"
	group := db.Session(&gorm.Session{NewDB: true})
	for i, col := range columns {
		expr, args := CaseInsensitiveLike(db, col, pattern)
		if i == 0 {
			group = group.Where(expr, args...)
		} else {
			group = group.Or(expr, args...)
		}
	}
	return db.Where(group)
}

// Paginate applies search, allowlisted filters, count, allowlisted sort, and offset/limit pagination.
func Paginate[T any](db *gorm.DB, params PageParams, cfg QueryConfig) ([]T, int64, error) {
	if cfg.DefaultPerPage <= 0 {
		cfg.DefaultPerPage = DefaultPerPage
	}
	if cfg.MaxPerPage <= 0 {
		cfg.MaxPerPage = DefaultMaxPerPage
	}
	page := params.Page
	if page < 1 {
		page = 1
	}
	perPage := params.PerPage
	if params.All {
		page = 1
		perPage = cfg.MaxPerPage
	} else {
		if perPage < 1 {
			perPage = cfg.DefaultPerPage
		}
		if perPage > cfg.MaxPerPage {
			perPage = cfg.MaxPerPage
		}
	}

	var modelInstance T
	q := db.Model(&modelInstance)
	q = ApplySearch(q, params.Query, cfg.SearchColumns)

	var err error
	q, err = ApplyFilters(q, params.Filters, cfg.AllowedFilters)
	if err != nil {
		return nil, 0, err
	}

	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	listQ, err := ApplySort(q.Session(&gorm.Session{}), params.Sort, cfg.AllowedSorts, cfg.DefaultSort)
	if err != nil {
		return nil, 0, err
	}

	if total == 0 {
		return make([]T, 0), 0, nil
	}
	if params.All && total < int64(perPage) {
		perPage = int(total)
	}

	offset := (page - 1) * perPage
	items := make([]T, 0)
	if err := listQ.Offset(offset).Limit(perPage).Find(&items).Error; err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

func buildFilterPredicate(db *gorm.DB, col, op string, value any) (string, []any, error) {
	switch op {
	case "eq":
		if value == nil {
			return col + " IS NULL", nil, nil
		}
		return col + " = ?", []any{value}, nil

	case "neq":
		if value == nil {
			return col + " IS NOT NULL", nil, nil
		}
		return col + " <> ?", []any{value}, nil

	case "gt":
		if value == nil {
			return "", nil, fmt.Errorf("%w: gt requires non-null value", ErrInvalidFilterValue)
		}
		return col + " > ?", []any{value}, nil

	case "gte":
		if value == nil {
			return "", nil, fmt.Errorf("%w: gte requires non-null value", ErrInvalidFilterValue)
		}
		return col + " >= ?", []any{value}, nil

	case "lt":
		if value == nil {
			return "", nil, fmt.Errorf("%w: lt requires non-null value", ErrInvalidFilterValue)
		}
		return col + " < ?", []any{value}, nil

	case "lte":
		if value == nil {
			return "", nil, fmt.Errorf("%w: lte requires non-null value", ErrInvalidFilterValue)
		}
		return col + " <= ?", []any{value}, nil

	case "contains":
		if value == nil {
			return "", nil, fmt.Errorf("%w: contains requires non-null value", ErrInvalidFilterValue)
		}
		pattern := "%" + escapeLike(fmt.Sprint(value)) + "%"
		expr, args := CaseInsensitiveLike(db, col, pattern)
		return expr, args, nil

	case "in":
		items, ok := normalizeInValues(value)
		if !ok || len(items) == 0 {
			return "", nil, fmt.Errorf("%w: in requires a non-empty array", ErrInvalidFilterValue)
		}
		return col + " IN ?", []any{items}, nil

	case "null":
		return col + " IS NULL", nil, nil

	case "notnull":
		return col + " IS NOT NULL", nil, nil

	default:
		return "", nil, fmt.Errorf("%w: %q", ErrInvalidFilterOp, op)
	}
}

func normalizeInValues(val any) ([]any, bool) {
	if val == nil {
		return nil, false
	}
	rv := reflect.ValueOf(val)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := 0; i < rv.Len(); i++ {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
