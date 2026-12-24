package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/model"
)

// PlanDTO is the normalized Yabox API representation of a Plan with prices in integer cents.
type PlanDTO struct {
	ID                 int64            `json:"id"`
	GroupID            *int64           `json:"group_id"`
	TransferGB         int64            `json:"transfer_gb"`
	Name               string           `json:"name"`
	Prices             map[string]int64 `json:"prices"`
	Sell               bool             `json:"sell"`
	Show               bool             `json:"show"`
	Renew              bool             `json:"renew"`
	SpeedLimit         *int             `json:"speed_limit"`
	DeviceLimit        *int             `json:"device_limit"`
	Sort               *int             `json:"sort"`
	Content            string           `json:"content"`
	RawContent         string           `json:"raw_content,omitempty"`
	Tags               []string         `json:"tags"`
	ResetTrafficMethod *int             `json:"reset_traffic_method"`
	CapacityLimit      *int             `json:"capacity_limit"`
	RemainingCapacity  *int             `json:"remaining_capacity"`
	SoldOut            bool             `json:"sold_out"`
	UsersCount         int64            `json:"users_count"`
	ActiveUsersCount   int64            `json:"active_users_count"`
	CreatedAt          int64            `json:"created_at"`
	UpdatedAt          int64            `json:"updated_at"`
}

// SavePlanInput carries admin create/update payload for v2_plan with prices in integer cents.
type SavePlanInput struct {
	ID                 *int64           `json:"id,omitempty"`
	GroupID            *int64           `json:"group_id"`
	TransferGB         int64            `json:"transfer_gb"`
	Name               string           `json:"name"`
	Prices             map[string]int64 `json:"prices"`
	Sell               bool             `json:"sell"`
	Show               bool             `json:"show"`
	Renew              bool             `json:"renew"`
	SpeedLimit         *int             `json:"speed_limit"`
	DeviceLimit        *int             `json:"device_limit"`
	Content            *string          `json:"content"`
	Tags               []string         `json:"tags"`
	ResetTrafficMethod *int             `json:"reset_traffic_method"`
	CapacityLimit      *int             `json:"capacity_limit"`
	ForceUpdate        bool             `json:"force_update"`
}

// PlanService manages subscription plans, capacity tracking, yuan<->cents translation, and bulk user sync.
type PlanService struct {
	db           *gorm.DB
	settings     *SettingService
	trafficReset *TrafficResetService
	nodeSync     NodeSyncNotifier
}

// NewPlanService constructs a PlanService.
func NewPlanService(db *gorm.DB, settings *SettingService, trafficReset *TrafficResetService) *PlanService {
	return &PlanService{
		db:           db,
		settings:     settings,
		trafficReset: trafficReset,
		nodeSync:     NoopNodeSyncNotifier{},
	}
}

func (s *PlanService) SetNodeSync(n NodeSyncNotifier) {
	if n != nil {
		s.nodeSync = n
	}
}

// List returns plans for either public catalog (includeHidden=false) or Admin Console (includeHidden=true).
func (s *PlanService) List(ctx context.Context, includeHidden bool) ([]PlanDTO, error) {
	q := s.db.WithContext(ctx).Model(&model.Plan{})
	if !includeHidden {
		q = q.Where("show = ? AND sell = ?", true, true)
	}
	var plans []model.Plan
	if err := q.Order("COALESCE(sort, 0) ASC, id ASC").Find(&plans).Error; err != nil {
		return nil, err
	}
	return s.toDTOs(ctx, plans, includeHidden)
}

// ListForUser returns sellable visible plans plus the user's current plan if renewable.
func (s *PlanService) ListForUser(ctx context.Context, user *model.User) ([]PlanDTO, error) {
	var plans []model.Plan
	q := s.db.WithContext(ctx).Model(&model.Plan{})
	if user != nil && user.PlanID != nil {
		q = q.Where("(show = ? AND sell = ?) OR (id = ? AND renew = ?)", true, true, *user.PlanID, true)
	} else {
		q = q.Where("show = ? AND sell = ?", true, true)
	}
	if err := q.Order("COALESCE(sort, 0) ASC, id ASC").Find(&plans).Error; err != nil {
		return nil, err
	}
	return s.toDTOs(ctx, plans, false)
}

// GetByID fetches a single plan model by ID.
func (s *PlanService) GetByID(ctx context.Context, id int64) (*model.Plan, error) {
	var plan model.Plan
	if err := s.db.WithContext(ctx).First(&plan, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Plan not found")
		}
		return nil, err
	}
	return &plan, nil
}

// GetDTOByID fetches a single plan DTO with capacity and rendered template variables.
func (s *PlanService) GetDTOByID(ctx context.Context, id int64, includeRaw bool) (*PlanDTO, error) {
	plan, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	dtos, err := s.toDTOs(ctx, []model.Plan{*plan}, includeRaw)
	if err != nil || len(dtos) == 0 {
		return nil, err
	}
	return &dtos[0], nil
}

// HasCapacity checks whether plan has available capacity (CapacityLimit == nil means unlimited;
// CapacityLimit <= 0 or activeUsers >= limit means sold out).
func (s *PlanService) HasCapacity(ctx context.Context, plan *model.Plan, excludeUserID int64) (*int, bool, error) {
	return s.hasCapacityDB(ctx, s.db, plan, excludeUserID)
}

func (s *PlanService) hasCapacityDB(ctx context.Context, db *gorm.DB, plan *model.Plan, excludeUserID int64) (*int, bool, error) {
	if plan == nil {
		return nil, false, ErrNotFound("Plan not found")
	}
	if plan.CapacityLimit == nil {
		return nil, true, nil
	}
	limit := *plan.CapacityLimit
	if limit <= 0 {
		zero := 0
		return &zero, false, nil
	}
	now := time.Now().Unix()
	q := db.WithContext(ctx).Model(&model.User{}).
		Where("plan_id = ? AND banned = ? AND (expired_at IS NULL OR expired_at > ?)", plan.ID, false, now)
	if excludeUserID > 0 {
		q = q.Where("id <> ?", excludeUserID)
	}
	var activeCount int64
	if err := q.Count(&activeCount).Error; err != nil {
		return nil, false, err
	}
	rem := limit - int(activeCount)
	if rem <= 0 {
		zero := 0
		return &zero, false, nil
	}
	return &rem, true, nil
}

// ValidatePurchase enforces plan sell/renew/change/period/capacity rules before order creation.
func (s *PlanService) ValidatePurchase(ctx context.Context, user *model.User, plan *model.Plan, period string) error {
	return s.ValidatePurchaseTx(ctx, s.db, user, plan, period)
}

// ValidatePurchaseTx enforces plan purchase rules using tx (safe inside SQLite single-conn transactions).
func (s *PlanService) ValidatePurchaseTx(ctx context.Context, tx *gorm.DB, user *model.User, plan *model.Plan, period string) error {
	if plan == nil {
		return ErrNotFound("Plan not found")
	}
	normPeriod := model.NormalizePeriodKey(period)
	if _, ok := plan.PriceInCents(normPeriod); !ok {
		return ErrInvalidInput("Selected billing period is not available for this plan")
	}

	now := time.Now().Unix()
	isSameActivePlan := user != nil && user.PlanID != nil && *user.PlanID == plan.ID && (user.ExpiredAt == nil || *user.ExpiredAt > now)
	isOtherActivePlan := user != nil && user.PlanID != nil && *user.PlanID != plan.ID && (user.ExpiredAt == nil || *user.ExpiredAt > now)

	if normPeriod == model.PeriodResetTraffic {
		if !isSameActivePlan {
			return ErrInvalidInput("Traffic reset is only available for your active plan")
		}
		return nil
	}

	if isSameActivePlan {
		if !plan.Renew {
			return ErrForbidden("This plan cannot be renewed")
		}
		return nil
	}

	if isOtherActivePlan && !s.settings.GetBool(ctx, "plan_change_enable", true) {
		return ErrForbidden("Changing plans is currently disabled")
	}

	if !plan.Sell {
		return ErrForbidden("This plan is not available for new purchases")
	}

	var excludeUID int64
	if user != nil {
		excludeUID = user.ID
	}
	_, ok, err := s.hasCapacityDB(ctx, tx, plan, excludeUID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrConflict("This plan is currently sold out")
	}
	return nil
}

// Save creates or updates a plan (translating integer cents -> float yuan in DB),
// recalculating next_reset_at if reset_traffic_method changed, and optionally syncing existing users.
func (s *PlanService) Save(ctx context.Context, input SavePlanInput) (*model.Plan, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, ErrValidation("Plan name is required", map[string]string{"name": "required"})
	}
	if input.TransferGB < 0 {
		return nil, ErrValidation("Transfer quota must be non-negative", map[string]string{"transfer_gb": "must be >= 0"})
	}

	var (
		saved              model.Plan
		resetMethodChanged bool
	)

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		transfer := input.TransferGB
		if input.ID != nil && *input.ID > 0 {
			var existing model.Plan
			if err := tx.First(&existing, *input.ID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrNotFound("Plan not found")
				}
				return err
			}
			resetMethodChanged = !intPtrEqual(existing.ResetTrafficMethod, input.ResetTrafficMethod)
			existing.GroupID = input.GroupID
			existing.TransferEnable = &transfer
			existing.Name = name
			existing.SetPricesFromCents(input.Prices)
			existing.Sell = input.Sell
			existing.Show = input.Show
			existing.Renew = input.Renew
			existing.SpeedLimit = input.SpeedLimit
			existing.DeviceLimit = input.DeviceLimit
			existing.Content = input.Content
			existing.Tags = model.StringSlice(input.Tags)
			existing.ResetTrafficMethod = input.ResetTrafficMethod
			existing.CapacityLimit = input.CapacityLimit
			if err := tx.Save(&existing).Error; err != nil {
				return err
			}
			saved = existing
			return nil
		}

		p := model.Plan{
			GroupID:            input.GroupID,
			TransferEnable:     &transfer,
			Name:               name,
			Sell:               input.Sell,
			Show:               input.Show,
			Renew:              input.Renew,
			SpeedLimit:         input.SpeedLimit,
			DeviceLimit:        input.DeviceLimit,
			Content:            input.Content,
			Tags:               model.StringSlice(input.Tags),
			ResetTrafficMethod: input.ResetTrafficMethod,
			CapacityLimit:      input.CapacityLimit,
		}
		p.SetPricesFromCents(input.Prices)
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		// GORM omits nil pointer fields on Create, allowing SQL column DEFAULT 0 to apply
		// to capacity_limit and reset_traffic_method. Explicitly persist NULL when nil.
		nullFixes := map[string]any{}
		if input.CapacityLimit == nil {
			nullFixes["capacity_limit"] = nil
		}
		if input.ResetTrafficMethod == nil {
			nullFixes["reset_traffic_method"] = nil
		}
		if len(nullFixes) > 0 {
			if err := tx.Model(&model.Plan{}).Where("id = ?", p.ID).Updates(nullFixes).Error; err != nil {
				return err
			}
			p.CapacityLimit = input.CapacityLimit
			p.ResetTrafficMethod = input.ResetTrafficMethod
		}
		saved = p
		return nil
	})
	if err != nil {
		return nil, err
	}

	if input.ForceUpdate {
		if _, err := s.ForceUpdateUsers(ctx, saved.ID); err != nil {
			return nil, err
		}
	} else if resetMethodChanged && s.trafficReset != nil {
		_ = s.recalcActiveUsersResetTime(ctx, &saved)
	}

	return &saved, nil
}

// UpdateFlags toggles show/sell/renew flags on a plan.
func (s *PlanService) UpdateFlags(ctx context.Context, id int64, show, sell, renew *bool) error {
	updates := map[string]any{"updated_at": time.Now().Unix()}
	if show != nil {
		updates["show"] = *show
	}
	if sell != nil {
		updates["sell"] = *sell
	}
	if renew != nil {
		updates["renew"] = *renew
	}
	res := s.db.WithContext(ctx).Model(&model.Plan{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Plan not found")
	}
	return nil
}

// Reorder updates plan sort weights according to ids order.
func (s *PlanService) Reorder(ctx context.Context, ids []int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, id := range ids {
			if err := tx.Model(&model.Plan{}).Where("id = ?", id).Update("sort", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// Delete removes a plan only when no users or orders reference it.
func (s *PlanService) Delete(ctx context.Context, id int64) error {
	var userCount, orderCount int64
	_ = s.db.WithContext(ctx).Model(&model.User{}).Where("plan_id = ?", id).Count(&userCount).Error
	if userCount > 0 {
		return ErrConflict("Cannot delete plan with assigned users")
	}
	_ = s.db.WithContext(ctx).Model(&model.Order{}).Where("plan_id = ?", id).Count(&orderCount).Error
	if orderCount > 0 {
		return ErrConflict("Cannot delete plan referenced by existing orders")
	}
	res := s.db.WithContext(ctx).Delete(&model.Plan{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Plan not found")
	}
	return nil
}

// ForceUpdateUsers propagates group_id, transfer_enable, speed_limit, device_limit, and next_reset_at
// to all existing users on planID and notifies connected proxy nodes via NodeSyncNotifier.
func (s *PlanService) ForceUpdateUsers(ctx context.Context, planID int64) (int64, error) {
	plan, err := s.GetByID(ctx, planID)
	if err != nil {
		return 0, err
	}

	var users []model.User
	if err := s.db.WithContext(ctx).Where("plan_id = ?", planID).Find(&users).Error; err != nil {
		return 0, err
	}
	if len(users) == 0 {
		return 0, nil
	}

	now := time.Now().UTC()
	transferBytes := plan.TransferEnableBytes()
	oldGroups := make(map[int64]*int64, len(users))
	if s.settings != nil {
		_, _ = s.settings.All(ctx)
	}

	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i := range users {
			u := &users[i]
			if u.GroupID != nil {
				g := *u.GroupID
				oldGroups[u.ID] = &g
			}
			u.GroupID = plan.GroupID
			u.TransferEnable = transferBytes
			u.SpeedLimit = plan.SpeedLimit
			u.DeviceLimit = plan.DeviceLimit
			if s.trafficReset != nil {
				u.NextResetAt = s.trafficReset.CalcNextResetAt(ctx, u, plan, now)
			}
			if err := tx.Model(&model.User{}).Where("id = ?", u.ID).Updates(map[string]any{
				"group_id":        u.GroupID,
				"transfer_enable": u.TransferEnable,
				"speed_limit":     u.SpeedLimit,
				"device_limit":    u.DeviceLimit,
				"next_reset_at":   u.NextResetAt,
				"updated_at":      now.Unix(),
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	for _, u := range users {
		s.nodeSync.NotifyUserDelta(ctx, u.ID, "update", oldGroups[u.ID])
	}
	return int64(len(users)), nil
}

func (s *PlanService) recalcActiveUsersResetTime(ctx context.Context, plan *model.Plan) error {
	now := time.Now().UTC()
	var users []model.User
	if err := s.db.WithContext(ctx).
		Where("plan_id = ? AND banned = ? AND (expired_at IS NULL OR expired_at > ?)", plan.ID, false, now.Unix()).
		Find(&users).Error; err != nil {
		return err
	}
	for i := range users {
		next := s.trafficReset.CalcNextResetAt(ctx, &users[i], plan, now)
		_ = s.db.WithContext(ctx).Model(&model.User{}).
			Where("id = ?", users[i].ID).
			Update("next_reset_at", next).Error
	}
	return nil
}

func (s *PlanService) toDTOs(ctx context.Context, plans []model.Plan, includeRaw bool) ([]PlanDTO, error) {
	if len(plans) == 0 {
		return []PlanDTO{}, nil
	}

	ids := make([]int64, len(plans))
	for i, p := range plans {
		ids[i] = p.ID
	}

	totalCounts := make(map[int64]int64)
	activeCounts := make(map[int64]int64)

	var totalRows []struct {
		PlanID int64
		Count  int64
	}
	_ = s.db.WithContext(ctx).Model(&model.User{}).
		Select("plan_id, COUNT(*) as count").
		Where("plan_id IN ?", ids).
		Group("plan_id").
		Scan(&totalRows).Error
	for _, r := range totalRows {
		totalCounts[r.PlanID] = r.Count
	}

	now := time.Now().Unix()
	var activeRows []struct {
		PlanID int64
		Count  int64
	}
	_ = s.db.WithContext(ctx).Model(&model.User{}).
		Select("plan_id, COUNT(*) as count").
		Where("plan_id IN ? AND banned = ? AND (expired_at IS NULL OR expired_at > ?)", ids, false, now).
		Group("plan_id").
		Scan(&activeRows).Error
	for _, r := range activeRows {
		activeCounts[r.PlanID] = r.Count
	}

	out := make([]PlanDTO, 0, len(plans))
	for i := range plans {
		p := &plans[i]
		var transferGB int64
		if p.TransferEnable != nil {
			transferGB = *p.TransferEnable
		}
		rawContent := ""
		if p.Content != nil {
			rawContent = *p.Content
		}
		rendered := s.renderPlanContent(ctx, p, rawContent)

		var remCap *int
		soldOut := false
		if p.CapacityLimit != nil {
			rem := *p.CapacityLimit - int(activeCounts[p.ID])
			if rem <= 0 {
				rem = 0
				soldOut = true
			}
			remCap = &rem
		}

		tags := []string{}
		if p.Tags != nil {
			tags = []string(p.Tags)
		}

		dto := PlanDTO{
			ID:                 p.ID,
			GroupID:            p.GroupID,
			TransferGB:         transferGB,
			Name:               p.Name,
			Prices:             p.PricesInCents(),
			Sell:               p.Sell,
			Show:               p.Show,
			Renew:              p.Renew,
			SpeedLimit:         p.SpeedLimit,
			DeviceLimit:        p.DeviceLimit,
			Sort:               p.Sort,
			Content:            rendered,
			Tags:               tags,
			ResetTrafficMethod: p.ResetTrafficMethod,
			CapacityLimit:      p.CapacityLimit,
			RemainingCapacity:  remCap,
			SoldOut:            soldOut,
			UsersCount:         totalCounts[p.ID],
			ActiveUsersCount:   activeCounts[p.ID],
			CreatedAt:          p.CreatedAt,
			UpdatedAt:          p.UpdatedAt,
		}
		if includeRaw {
			dto.RawContent = rawContent
		}
		out = append(out, dto)
	}
	return out, nil
}

func (s *PlanService) renderPlanContent(ctx context.Context, p *model.Plan, content string) string {
	if content == "" || !strings.Contains(content, "{{") {
		return content
	}
	transfer := "0 GB"
	if p.TransferEnable != nil {
		transfer = fmt.Sprintf("%d GB", *p.TransferEnable)
	}
	speed := "Unlimited"
	if p.SpeedLimit != nil && *p.SpeedLimit > 0 {
		speed = strconv.Itoa(*p.SpeedLimit) + " Mbps"
	}
	devices := "Unlimited"
	if p.DeviceLimit != nil && *p.DeviceLimit > 0 {
		devices = strconv.Itoa(*p.DeviceLimit)
	}
	method := model.ResetMethodFirstDayMonth
	if s.trafficReset != nil {
		method = s.trafficReset.ResolveResetMethod(ctx, p)
	}
	resetLabel := ResetTypeForMethod(method)

	replacer := strings.NewReplacer(
		"{{transfer}}", transfer,
		"{{speed}}", speed,
		"{{devices}}", devices,
		"{{reset_method}}", resetLabel,
	)
	return replacer.Replace(content)
}

func intPtrEqual(a, b *int) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
