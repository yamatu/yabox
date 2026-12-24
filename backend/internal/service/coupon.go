package service

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

// CouponQueryConfig defines strict allowlisted columns for Admin coupon queries.
func CouponQueryConfig() database.QueryConfig {
	return database.QueryConfig{
		AllowedFilters: map[string]string{
			"id":         "id",
			"code":       "code",
			"name":       "name",
			"type":       "type",
			"show":       "show",
			"started_at": "started_at",
			"ended_at":   "ended_at",
		},
		AllowedSorts: map[string]string{
			"id":         "id",
			"name":       "name",
			"value":      "value",
			"started_at": "started_at",
			"ended_at":   "ended_at",
			"created_at": "created_at",
		},
		SearchColumns:  []string{"code", "name"},
		DefaultSort:    "id DESC",
		DefaultPerPage: database.DefaultPerPage,
		MaxPerPage:     database.AdminMaxPerPage,
	}
}

// SaveCouponInput carries create/update payload for v2_coupon.
type SaveCouponInput struct {
	ID               *int64   `json:"id,omitempty"`
	Code             string   `json:"code"`
	Name             string   `json:"name"`
	Type             int      `json:"type"`  // 1=fixed cents, 2=percent (1..100)
	Value            int64    `json:"value"`
	Show             bool     `json:"show"`
	LimitUse         *int     `json:"limit_use"`
	LimitUseWithUser *int     `json:"limit_use_with_user"`
	LimitPlanIDs     []string `json:"limit_plan_ids"`
	LimitPeriod      []string `json:"limit_period"`
	StartedAt        int64    `json:"started_at"`
	EndedAt          int64    `json:"ended_at"`
}

// BatchCouponInput generates multiple unique coupon codes with shared rules.
type BatchCouponInput struct {
	SaveCouponInput
	Count  int    `json:"count"`
	Prefix string `json:"prefix"`
}

// CouponService manages discount coupons, order validation, and batch CSV export.
type CouponService struct {
	db *gorm.DB
}

func NewCouponService(db *gorm.DB) *CouponService {
	return &CouponService{db: db}
}

// List returns paginated coupons with allowlisted filtering & sorting.
func (s *CouponService) List(ctx context.Context, params database.PageParams) ([]model.Coupon, int64, error) {
	items, total, err := database.Paginate[model.Coupon](s.db.WithContext(ctx), params, CouponQueryConfig())
	if err != nil {
		return nil, 0, ErrInvalidInput(err.Error())
	}
	return items, total, nil
}

// GetByID retrieves a coupon by ID.
func (s *CouponService) GetByID(ctx context.Context, id int64) (*model.Coupon, error) {
	var c model.Coupon
	if err := s.db.WithContext(ctx).First(&c, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Coupon not found")
		}
		return nil, err
	}
	return &c, nil
}

// Save creates or updates a single coupon.
func (s *CouponService) Save(ctx context.Context, input SaveCouponInput) (*model.Coupon, error) {
	if err := validateCouponInput(&input); err != nil {
		return nil, err
	}
	code := strings.TrimSpace(input.Code)
	if code == "" {
		gen, err := crypto.GenerateRandomCode(8, "ABCDEFGHJKLMNPQRSTUVWXYZ23456789")
		if err != nil {
			return nil, err
		}
		code = gen
	}

	periods := normalizeCouponPeriods(input.LimitPeriod)

	if input.ID != nil && *input.ID > 0 {
		var existing model.Coupon
		if err := s.db.WithContext(ctx).First(&existing, *input.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrNotFound("Coupon not found")
			}
			return nil, err
		}
		existing.Code = code
		existing.Name = strings.TrimSpace(input.Name)
		existing.Type = input.Type
		existing.Value = input.Value
		existing.Show = input.Show
		existing.LimitUse = input.LimitUse
		existing.LimitUseWithUser = input.LimitUseWithUser
		existing.LimitPlanIDs = model.StringIDSlice(input.LimitPlanIDs)
		existing.LimitPeriod = model.StringSlice(periods)
		existing.StartedAt = input.StartedAt
		existing.EndedAt = input.EndedAt
		if err := s.db.WithContext(ctx).Save(&existing).Error; err != nil {
			return nil, err
		}
		return &existing, nil
	}

	c := model.Coupon{
		Code:             code,
		Name:             strings.TrimSpace(input.Name),
		Type:             input.Type,
		Value:            input.Value,
		Show:             input.Show,
		LimitUse:         input.LimitUse,
		LimitUseWithUser: input.LimitUseWithUser,
		LimitPlanIDs:     model.StringIDSlice(input.LimitPlanIDs),
		LimitPeriod:      model.StringSlice(periods),
		StartedAt:        input.StartedAt,
		EndedAt:          input.EndedAt,
	}
	if err := s.db.WithContext(ctx).Create(&c).Error; err != nil {
		return nil, err
	}
	return &c, nil
}

// BatchGenerate creates Count unique coupons in one transaction.
func (s *CouponService) BatchGenerate(ctx context.Context, input BatchCouponInput) ([]model.Coupon, error) {
	if err := validateCouponInput(&input.SaveCouponInput); err != nil {
		return nil, err
	}
	count := input.Count
	if count < 1 || count > 1000 {
		return nil, ErrInvalidInput("count must be between 1 and 1000")
	}
	prefix := strings.ToUpper(strings.TrimSpace(input.Prefix))
	periods := normalizeCouponPeriods(input.LimitPeriod)

	created := make([]model.Coupon, 0, count)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i := 0; i < count; i++ {
			randCode, err := crypto.GenerateRandomCode(8, "ABCDEFGHJKLMNPQRSTUVWXYZ23456789")
			if err != nil {
				return err
			}
			c := model.Coupon{
				Code:             prefix + randCode,
				Name:             strings.TrimSpace(input.Name),
				Type:             input.Type,
				Value:            input.Value,
				Show:             input.Show,
				LimitUse:         input.LimitUse,
				LimitUseWithUser: input.LimitUseWithUser,
				LimitPlanIDs:     model.StringIDSlice(input.LimitPlanIDs),
				LimitPeriod:      model.StringSlice(periods),
				StartedAt:        input.StartedAt,
				EndedAt:          input.EndedAt,
			}
			if err := tx.Create(&c).Error; err != nil {
				return err
			}
			created = append(created, c)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// ExportCouponsCSV serializes coupons to a UTF-8 BOM CSV byte slice.
func ExportCouponsCSV(coupons []model.Coupon) ([]byte, error) {
	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"code", "name", "type", "value", "started_at", "ended_at"})
	for _, c := range coupons {
		_ = w.Write([]string{
			c.Code,
			c.Name,
			strconv.Itoa(c.Type),
			strconv.FormatInt(c.Value, 10),
			strconv.FormatInt(c.StartedAt, 10),
			strconv.FormatInt(c.EndedAt, 10),
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// Toggle flips Coupon.Show and returns the new state.
func (s *CouponService) Toggle(ctx context.Context, id int64) (bool, error) {
	c, err := s.GetByID(ctx, id)
	if err != nil {
		return false, err
	}
	next := !c.Show
	if err := s.db.WithContext(ctx).Model(&model.Coupon{}).Where("id = ?", id).Update("show", next).Error; err != nil {
		return false, err
	}
	return next, nil
}

// Delete removes a coupon by ID.
func (s *CouponService) Delete(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Delete(&model.Coupon{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Coupon not found")
	}
	return nil
}

// Validate checks a coupon code for preview/checkout (non-locking).
func (s *CouponService) Validate(ctx context.Context, userID int64, code string, planID *int64, period string) (*model.Coupon, error) {
	var pid int64
	if planID != nil {
		pid = *planID
	}
	return s.validateTx(ctx, s.db, userID, code, pid, period, false)
}

// ValidateForOrderTx locks the coupon row inside an order transaction and verifies all eligibility rules.
func (s *CouponService) ValidateForOrderTx(ctx context.Context, tx *gorm.DB, userID int64, code string, planID int64, period string) (*model.Coupon, error) {
	return s.validateTx(ctx, tx, userID, code, planID, period, true)
}

func (s *CouponService) validateTx(ctx context.Context, db *gorm.DB, userID int64, code string, planID int64, period string, lock bool) (*model.Coupon, error) {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return nil, ErrCouponInvalid("Coupon code is required")
	}

	q := db.WithContext(ctx)
	if lock {
		q = lockForUpdate(q)
	}
	var c model.Coupon
	if err := q.Where("code = ?", trimmed).First(&c).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCouponInvalid("Invalid coupon code")
		}
		return nil, err
	}

	if !c.Show {
		return nil, ErrCouponInvalid("Coupon is not active")
	}

	now := time.Now().Unix()
	if c.StartedAt > now {
		return nil, ErrCouponInvalid("Coupon is not valid yet")
	}
	if c.EndedAt > 0 && c.EndedAt < now {
		return nil, ErrCouponInvalid("Coupon has expired")
	}

	if c.LimitUse != nil && *c.LimitUse <= 0 {
		return nil, ErrCouponInvalid("Coupon usage limit has been reached")
	}

	if planID > 0 && len(c.LimitPlanIDs) > 0 && !c.LimitPlanIDs.ContainsID(planID) {
		return nil, ErrCouponInvalid("Coupon does not apply to the selected plan")
	}

	if strings.TrimSpace(period) != "" && len(c.LimitPeriod) > 0 {
		normReq := model.NormalizePeriodKey(period)
		matched := false
		for _, allowed := range c.LimitPeriod {
			if model.NormalizePeriodKey(allowed) == normReq {
				matched = true
				break
			}
		}
		if !matched {
			return nil, ErrCouponInvalid("Coupon does not apply to the selected billing period")
		}
	}

	if userID > 0 && c.LimitUseWithUser != nil && *c.LimitUseWithUser > 0 {
		var used int64
		if err := db.WithContext(ctx).Model(&model.Order{}).
			Where("user_id = ? AND coupon_id = ? AND status NOT IN ?", userID, c.ID, []int{model.OrderStatusPending, model.OrderStatusCancelled}).
			Count(&used).Error; err != nil {
			return nil, err
		}
		if int(used) >= *c.LimitUseWithUser {
			return nil, ErrCouponInvalid("You have already reached the usage limit for this coupon")
		}
	}

	return &c, nil
}

// CalcDiscount computes the coupon discount in integer cents, clamped to [0, subtotal].
func CalcCouponDiscount(c *model.Coupon, subtotal int64) int64 {
	if c == nil || subtotal <= 0 {
		return 0
	}
	var disc int64
	switch c.Type {
	case model.CouponTypeFixed:
		disc = c.Value
	case model.CouponTypePercent:
		if c.Value > 0 {
			disc = subtotal * c.Value / 100
		}
	}
	if disc < 0 {
		disc = 0
	}
	if disc > subtotal {
		disc = subtotal
	}
	return disc
}

func validateCouponInput(in *SaveCouponInput) error {
	if strings.TrimSpace(in.Name) == "" {
		return ErrValidation("Coupon name is required", map[string]string{"name": "required"})
	}
	if in.Type != model.CouponTypeFixed && in.Type != model.CouponTypePercent {
		return ErrValidation("Invalid coupon type", map[string]string{"type": "must be 1 (fixed) or 2 (percent)"})
	}
	if in.Value <= 0 {
		return ErrValidation("Coupon value must be positive", map[string]string{"value": "must be > 0"})
	}
	if in.Type == model.CouponTypePercent && in.Value > 100 {
		return ErrValidation("Percent discount cannot exceed 100", map[string]string{"value": "must be <= 100"})
	}
	if in.EndedAt <= in.StartedAt {
		return ErrValidation("End time must be after start time", map[string]string{"ended_at": "must be > started_at"})
	}
	return nil
}

func normalizeCouponPeriods(periods []string) []string {
	if len(periods) == 0 {
		return nil
	}
	out := make([]string, 0, len(periods))
	for _, p := range periods {
		norm := model.NormalizePeriodKey(p)
		if norm != "" {
			out = append(out, norm)
		}
	}
	return out
}
