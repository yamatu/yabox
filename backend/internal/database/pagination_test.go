package database_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"yabox/internal/database"
	"yabox/internal/model"
)

func TestParsePageParamsLargeAndAll(t *testing.T) {
	gin.SetMode(gin.TestMode)

	parse := func(rawQuery string, defPP, maxPP int) database.PageParams {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/users?"+rawQuery, nil)
		params, err := database.ParsePageParams(c, defPP, maxPP)
		if err != nil {
			t.Fatalf("ParsePageParams(%q) failed: %v", rawQuery, err)
		}
		return params
	}

	// Default behavior
	pDef := parse("", 20, database.AdminMaxPerPage)
	if pDef.Page != 1 || pDef.PerPage != 20 || pDef.All {
		t.Fatalf("unexpected default params: %+v", pDef)
	}

	// Explicit large page sizes: 200, 500, 5000
	for _, want := range []int{200, 500, 5000} {
		p := parse(fmt.Sprintf("page=2&per_page=%d", want), 20, database.AdminMaxPerPage)
		if p.Page != 2 || p.PerPage != want || p.All {
			t.Fatalf("per_page=%d got %+v", want, p)
		}
	}

	// Excessive numeric value clamped to AdminMaxPerPage (5000)
	pClamped := parse("page=1&per_page=99999", 20, database.AdminMaxPerPage)
	if pClamped.PerPage != database.AdminMaxPerPage || pClamped.All {
		t.Fatalf("expected clamped per_page=%d, got %+v", database.AdminMaxPerPage, pClamped)
	}

	// per_page=all forces Page=1, All=true, PerPage=AdminMaxPerPage
	pAll := parse("page=7&per_page=all", 20, database.AdminMaxPerPage)
	if !pAll.All || pAll.Page != 1 || pAll.PerPage != database.AdminMaxPerPage {
		t.Fatalf("per_page=all got %+v", pAll)
	}
	effPage, effPP := pAll.EffectiveMeta(283)
	if effPage != 1 || effPP != 283 {
		t.Fatalf("EffectiveMeta(283) = (%d, %d), want (1, 283)", effPage, effPP)
	}

	// per_page=0 also enables All mode
	pZero := parse("page=4&per_page=0", 20, database.AdminMaxPerPage)
	if !pZero.All || pZero.Page != 1 || pZero.PerPage != database.AdminMaxPerPage {
		t.Fatalf("per_page=0 got %+v", pZero)
	}
}

func TestPaginate283UsersDeterministicAcrossAllPagesAndPerPageAll(t *testing.T) {
	db, err := database.Open(*openTestSQLite(t))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer database.Close(db)
	if err := database.Migrate(db); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}

	const totalUsers = 283
	batch := make([]model.User, 0, totalUsers)
	for i := 1; i <= totalUsers; i++ {
		batch = append(batch, model.User{
			Email:     fmt.Sprintf("user%03d@example.com", i),
			Password:  "hash",
			UUID:      fmt.Sprintf("00000000-0000-4000-8000-%012d", i),
			Token:     fmt.Sprintf("%032x", i),
			Balance:   1000, // intentionally identical to test tie-breaker determinism
			CreatedAt: 1700000000,
			UpdatedAt: 1700000000,
		})
	}
	if err := db.CreateInBatches(&batch, 100).Error; err != nil {
		t.Fatalf("seed 283 users failed: %v", err)
	}

	qCfg := database.QueryConfig{
		AllowedFilters: map[string]string{
			"email":   "email",
			"balance": "balance",
		},
		AllowedSorts: map[string]string{
			"id":         "id",
			"balance":    "balance",
			"created_at": "created_at",
		},
		SearchColumns:  []string{"email"},
		DefaultSort:    "id DESC",
		DefaultPerPage: database.DefaultPerPage,
		MaxPerPage:     database.AdminMaxPerPage,
	}

	// 1. Paginate per_page=20 across pages 1..15 with BOTH default sort AND non-unique sort ("balance:desc"):
	for _, sortExpr := range []string{"", "balance:desc", "created_at:asc"} {
		seen := make(map[int64]bool, totalUsers)
		for page := 1; page <= 15; page++ {
			items, total, err := database.Paginate[model.User](db, database.PageParams{
				Page:    page,
				PerPage: 20,
				Sort:    sortExpr,
			}, qCfg)
			if err != nil {
				t.Fatalf("sort=%q page=%d failed: %v", sortExpr, page, err)
			}
			if total != totalUsers {
				t.Fatalf("sort=%q page=%d total=%d, want %d", sortExpr, page, total, totalUsers)
			}
			wantLen := 20
			if page == 15 {
				wantLen = 3
			}
			if len(items) != wantLen {
				t.Fatalf("sort=%q page=%d len=%d, want %d", sortExpr, page, len(items), wantLen)
			}
			for _, u := range items {
				if seen[u.ID] {
					t.Fatalf("sort=%q duplicate user ID %d on page %d", sortExpr, u.ID, page)
				}
				seen[u.ID] = true
			}
		}
		if len(seen) != totalUsers {
			t.Fatalf("sort=%q collected %d distinct users, want %d", sortExpr, len(seen), totalUsers)
		}
	}

	// 2. per_page=500 returns all 283 users in one response.
	items500, total500, err := database.Paginate[model.User](db, database.PageParams{
		Page:    1,
		PerPage: 500,
	}, qCfg)
	if err != nil || total500 != totalUsers || len(items500) != totalUsers {
		t.Fatalf("per_page=500 got len=%d total=%d err=%v, want %d", len(items500), total500, err, totalUsers)
	}

	// 3. per_page=all (All: true) returns all 283 users regardless of Page.
	itemsAll, totalAll, err := database.Paginate[model.User](db, database.PageParams{
		Page:    5,
		PerPage: database.AdminMaxPerPage,
		All:     true,
	}, qCfg)
	if err != nil || totalAll != totalUsers || len(itemsAll) != totalUsers {
		t.Fatalf("per_page=all got len=%d total=%d err=%v, want %d", len(itemsAll), totalAll, err, totalUsers)
	}
}
