package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
	"yabox/pkg/crypto"
)

// festivalBonusWhitelist strictly limits which reward keys may be scaled by festival_bonus.
// CRITICAL SECURITY/BUG FIX: Never scale plan_id or invite_reward_rate!
var festivalBonusWhitelist = map[string]bool{
	"balance":            true,
	"transfer_enable":    true,
	"expire_days":        true,
	"device_limit":       true,
	"plan_validity_days": true,
}

// GiftCardTypeInfo describes a gift card type enum.
type GiftCardTypeInfo struct {
	Type  int    `json:"type"`
	Key   string `json:"key"`
	Label string `json:"label"`
}

// GiftCardTemplateDTO enriches GiftCardTemplate with accurate code usage counts.
type GiftCardTemplateDTO struct {
	model.GiftCardTemplate
	CodesCount int64 `json:"codes_count"`
	UsedCount  int64 `json:"used_count"`
}

// GiftCardUserBrief is the strictly minimized bound-user projection (fixing upstream PII leak!).
type GiftCardUserBrief struct {
	ID    int64  `json:"id"`
	Email string `json:"email"`
}

// GiftCardCodeDTO wraps GiftCardCode with template name and PII-safe bound user {id, email}.
type GiftCardCodeDTO struct {
	model.GiftCardCode
	TemplateName string             `json:"template_name,omitempty"`
	BoundUser    *GiftCardUserBrief `json:"bound_user,omitempty"`
}

// GiftCardUsageDTO formats a gift card usage record for Portal or Admin.
type GiftCardUsageDTO struct {
	ID                int64          `json:"id"`
	CodeID            int64          `json:"code_id"`
	CodeMasked        string         `json:"code_masked"`
	TemplateID        int64          `json:"template_id"`
	TemplateName      string         `json:"template_name"`
	UserID            int64          `json:"user_id"`
	UserEmail         string         `json:"user_email,omitempty"`
	InviteUserEmail   string         `json:"invite_user_email,omitempty"`
	RewardsGiven      map[string]any `json:"rewards_given"`
	InviteRewards     map[string]any `json:"invite_rewards,omitempty"`
	MultiplierApplied float64        `json:"multiplier_applied"`
	CreatedAt         int64          `json:"created_at"`
}

// GiftCardPreviewDTO is returned by Preview().
type GiftCardPreviewDTO struct {
	Template      GiftCardTemplateBrief `json:"template"`
	RewardPreview map[string]any        `json:"reward_preview"`
	CanRedeem     bool                  `json:"can_redeem"`
	Reason        string                `json:"reason,omitempty"`
	Multiplier    float64               `json:"multiplier"`
}

// GiftCardTemplateBrief contains non-sensitive display metadata for user preview.
type GiftCardTemplateBrief struct {
	ID              int64   `json:"id"`
	Name            string  `json:"name"`
	Type            int     `json:"type"`
	Description     *string `json:"description"`
	ThemeColor      string  `json:"theme_color"`
	Icon            *string `json:"icon"`
	BackgroundImage *string `json:"background_image"`
}

// GiftCardRedeemResult is returned after a successful transactional redemption.
type GiftCardRedeemResult struct {
	TemplateName      string         `json:"template_name"`
	RewardsGiven      map[string]any `json:"rewards_given"`
	InviteRewards     map[string]any `json:"invite_rewards,omitempty"`
	MultiplierApplied float64        `json:"multiplier_applied"`
}

// SaveGiftCardTemplateInput carries admin template create/update fields.
type SaveGiftCardTemplateInput struct {
	ID              *int64         `json:"id,omitempty"`
	Name            string         `json:"name"`
	Description     *string        `json:"description"`
	Type            int            `json:"type"` // 1 General, 2 Plan, 3 Mystery
	Status          bool           `json:"status"`
	Conditions      map[string]any `json:"conditions"`
	Rewards         map[string]any `json:"rewards"`
	Limits          map[string]any `json:"limits"`
	SpecialConfig   map[string]any `json:"special_config"`
	Icon            *string        `json:"icon"`
	BackgroundImage *string        `json:"background_image"`
	ThemeColor      string         `json:"theme_color"`
	Sort            int            `json:"sort"`
}

// GenerateGiftCardCodesInput configures batch gift card code creation.
type GenerateGiftCardCodesInput struct {
	TemplateID   int64  `json:"template_id"`
	Count        int    `json:"count"`
	Prefix       string `json:"prefix"`
	ExpiresHours int    `json:"expires_hours"`
	MaxUsage     int    `json:"max_usage"`
}

// GiftCardStatsDTO holds Operator Console gift card analytics.
type GiftCardStatsDTO struct {
	TotalTemplates int64               `json:"total_templates"`
	TotalCodes     int64               `json:"total_codes"`
	UnusedCodes    int64               `json:"unused_codes"`
	UsedCodes      int64               `json:"used_codes"`
	TotalUsages    int64               `json:"total_usages"`
	DailyUsages    []GiftCardDailyStat `json:"daily_usages"`
	TypeStats      []GiftCardTypeStat  `json:"type_stats"`
}

type GiftCardDailyStat struct {
	Date  string `json:"date"`
	Count int64  `json:"count"`
}

type GiftCardTypeStat struct {
	Type  int   `json:"type"`
	Count int64 `json:"count"`
}

// GiftCardService implements the complete Gift Card engine with row-locked redemption,
// Mystery Box weighted sampling, whitelisted festival bonuses, and PII-safe admin listings.
type GiftCardService struct {
	db           *gorm.DB
	trafficReset *TrafficResetService
	nodeSync     NodeSyncNotifier
}

func NewGiftCardService(db *gorm.DB, trafficReset *TrafficResetService) *GiftCardService {
	return &GiftCardService{
		db:           db,
		trafficReset: trafficReset,
		nodeSync:     NoopNodeSyncNotifier{},
	}
}

func (s *GiftCardService) SetNodeSync(n NodeSyncNotifier) {
	if n != nil {
		s.nodeSync = n
	}
}

// Types returns all supported gift card type descriptors.
func (s *GiftCardService) Types() []GiftCardTypeInfo {
	return []GiftCardTypeInfo{
		{Type: model.GiftCardTypeGeneral, Key: "general", Label: "General"},
		{Type: model.GiftCardTypePlan, Key: "plan", Label: "Plan"},
		{Type: model.GiftCardTypeMystery, Key: "mystery", Label: "Mystery Box"},
	}
}

// ListTemplates returns paginated gift card templates with accurate code/used counts.
func (s *GiftCardService) ListTemplates(ctx context.Context, cardType *int, status *bool, page, perPage int) ([]GiftCardTemplateDTO, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = database.DefaultPerPage
	}
	if perPage > database.AdminMaxPerPage {
		perPage = database.AdminMaxPerPage
	}
	q := s.db.WithContext(ctx).Model(&model.GiftCardTemplate{})
	if cardType != nil && *cardType > 0 {
		q = q.Where("type = ?", *cardType)
	}
	if status != nil {
		q = q.Where("status = ?", *status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.GiftCardTemplate
	if err := q.Order("sort ASC, id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	if len(rows) == 0 {
		return []GiftCardTemplateDTO{}, total, nil
	}

	ids := make([]int64, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	codeCounts := map[int64]int64{}
	usedCounts := map[int64]int64{}

	var codeAgg []struct {
		TemplateID int64
		Total      int64
		Used       int64
	}
	_ = s.db.WithContext(ctx).Model(&model.GiftCardCode{}).
		Select("template_id, COUNT(*) as total, COALESCE(SUM(usage_count), 0) as used").
		Where("template_id IN ?", ids).
		Group("template_id").
		Scan(&codeAgg).Error
	for _, a := range codeAgg {
		codeCounts[a.TemplateID] = a.Total
		usedCounts[a.TemplateID] = a.Used
	}

	out := make([]GiftCardTemplateDTO, 0, len(rows))
	for _, r := range rows {
		out = append(out, GiftCardTemplateDTO{
			GiftCardTemplate: r,
			CodesCount:       codeCounts[r.ID],
			UsedCount:        usedCounts[r.ID],
		})
	}
	return out, total, nil
}

// SaveTemplate creates or updates a gift card template.
func (s *GiftCardService) SaveTemplate(ctx context.Context, adminID int64, input SaveGiftCardTemplateInput) (*model.GiftCardTemplate, error) {
	if strings.TrimSpace(input.Name) == "" {
		return nil, ErrValidation("Template name is required", map[string]string{"name": "required"})
	}
	if input.Type != model.GiftCardTypeGeneral && input.Type != model.GiftCardTypePlan && input.Type != model.GiftCardTypeMystery {
		return nil, ErrValidation("Invalid gift card type", map[string]string{"type": "must be 1, 2, or 3"})
	}
	if len(input.Rewards) == 0 {
		return nil, ErrValidation("Rewards configuration is required", map[string]string{"rewards": "required"})
	}
	color := strings.TrimSpace(input.ThemeColor)
	if color == "" {
		color = "#1890ff"
	}

	if input.ID != nil && *input.ID > 0 {
		var existing model.GiftCardTemplate
		if err := s.db.WithContext(ctx).First(&existing, *input.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrNotFound("Gift card template not found")
			}
			return nil, err
		}
		existing.Name = strings.TrimSpace(input.Name)
		existing.Description = input.Description
		existing.Type = input.Type
		existing.Status = input.Status
		existing.Conditions = model.JSONMap(input.Conditions)
		existing.Rewards = model.JSONMap(input.Rewards)
		existing.Limits = model.JSONMap(input.Limits)
		existing.SpecialConfig = model.JSONMap(input.SpecialConfig)
		existing.Icon = input.Icon
		existing.BackgroundImage = input.BackgroundImage
		existing.ThemeColor = color
		existing.Sort = input.Sort
		if err := s.db.WithContext(ctx).Save(&existing).Error; err != nil {
			return nil, err
		}
		return &existing, nil
	}

	tpl := model.GiftCardTemplate{
		Name:            strings.TrimSpace(input.Name),
		Description:     input.Description,
		Type:            input.Type,
		Status:          input.Status,
		Conditions:      model.JSONMap(input.Conditions),
		Rewards:         model.JSONMap(input.Rewards),
		Limits:          model.JSONMap(input.Limits),
		SpecialConfig:   model.JSONMap(input.SpecialConfig),
		Icon:            input.Icon,
		BackgroundImage: input.BackgroundImage,
		ThemeColor:      color,
		Sort:            input.Sort,
		AdminID:         adminID,
	}
	if err := s.db.WithContext(ctx).Create(&tpl).Error; err != nil {
		return nil, err
	}
	return &tpl, nil
}

// DeleteTemplate deletes a template if no codes have been redeemed against it.
func (s *GiftCardService) DeleteTemplate(ctx context.Context, id int64) error {
	var used int64
	_ = s.db.WithContext(ctx).Model(&model.GiftCardUsage{}).Where("template_id = ?", id).Count(&used).Error
	if used > 0 {
		return ErrConflict("Cannot delete template with existing redemption records")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("template_id = ?", id).Delete(&model.GiftCardCode{}).Error; err != nil {
			return err
		}
		res := tx.Delete(&model.GiftCardTemplate{}, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound("Gift card template not found")
		}
		return nil
	})
}

// GenerateCodes creates a batch of 1..10000 unique gift card codes for a template.
func (s *GiftCardService) GenerateCodes(ctx context.Context, input GenerateGiftCardCodesInput) (string, []model.GiftCardCode, error) {
	if input.Count < 1 || input.Count > 10000 {
		return "", nil, ErrValidation("Count must be between 1 and 10000", map[string]string{"count": "1..10000"})
	}
	var tpl model.GiftCardTemplate
	if err := s.db.WithContext(ctx).First(&tpl, input.TemplateID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil, ErrNotFound("Gift card template not found")
		}
		return "", nil, err
	}

	maxUsage := input.MaxUsage
	if maxUsage < 1 {
		maxUsage = 1
	}
	prefix := strings.ToUpper(strings.TrimSpace(input.Prefix))
	if len(prefix) > 16 {
		prefix = prefix[:16]
	}

	batchRand, err := crypto.RandomHex(6)
	if err != nil {
		return "", nil, err
	}
	batchID := "batch_" + batchRand

	var expiresAt *int64
	if input.ExpiresHours > 0 {
		exp := time.Now().Add(time.Duration(input.ExpiresHours) * time.Hour).Unix()
		expiresAt = &exp
	}

	codes := make([]model.GiftCardCode, 0, input.Count)
	seen := make(map[string]struct{}, input.Count)
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	codeLen := 12
	if len(prefix)+codeLen > 32 {
		codeLen = 32 - len(prefix)
	}
	if codeLen < 8 {
		codeLen = 8
	}

	for len(codes) < input.Count {
		randPart, err := crypto.GenerateRandomCode(codeLen, alphabet)
		if err != nil {
			return "", nil, err
		}
		full := prefix + randPart
		if _, dup := seen[full]; dup {
			continue
		}
		seen[full] = struct{}{}
		b := batchID
		codes = append(codes, model.GiftCardCode{
			TemplateID: tpl.ID,
			Code:       full,
			BatchID:    &b,
			Status:     model.GiftCardCodeUnused,
			ExpiresAt:  expiresAt,
			MaxUsage:   maxUsage,
		})
	}

	if err := s.db.WithContext(ctx).CreateInBatches(&codes, 200).Error; err != nil {
		return "", nil, err
	}
	return batchID, codes, nil
}

// ListCodes returns paginated codes with strictly minimized bound_user {id, email} (NEVER raw User PII!).
func (s *GiftCardService) ListCodes(ctx context.Context, templateID *int64, batchID string, status *int, page, perPage int) ([]GiftCardCodeDTO, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = database.DefaultPerPage
	}
	if perPage > database.AdminMaxPerPage {
		perPage = database.AdminMaxPerPage
	}
	q := s.db.WithContext(ctx).Model(&model.GiftCardCode{})
	if templateID != nil && *templateID > 0 {
		q = q.Where("template_id = ?", *templateID)
	}
	if strings.TrimSpace(batchID) != "" {
		q = q.Where("batch_id = ?", strings.TrimSpace(batchID))
	}
	if status != nil {
		q = q.Where("status = ?", *status)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.GiftCardCode
	if err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	if len(rows) == 0 {
		return []GiftCardCodeDTO{}, total, nil
	}

	tplNames := map[int64]string{}
	tplSeen := map[int64]struct{}{}
	tplIDs := make([]int64, 0)
	userSeen := map[int64]struct{}{}
	userIDs := make([]int64, 0)
	for _, r := range rows {
		if _, ok := tplSeen[r.TemplateID]; !ok {
			tplSeen[r.TemplateID] = struct{}{}
			tplIDs = append(tplIDs, r.TemplateID)
		}
		if r.UserID != nil && *r.UserID > 0 {
			if _, ok := userSeen[*r.UserID]; !ok {
				userSeen[*r.UserID] = struct{}{}
				userIDs = append(userIDs, *r.UserID)
			}
		}
	}
	for i := 0; i < len(tplIDs); i += 500 {
		end := i + 500
		if end > len(tplIDs) {
			end = len(tplIDs)
		}
		var tpls []struct {
			ID   int64
			Name string
		}
		_ = s.db.WithContext(ctx).Model(&model.GiftCardTemplate{}).Select("id, name").Where("id IN ?", tplIDs[i:end]).Scan(&tpls).Error
		for _, t := range tpls {
			tplNames[t.ID] = t.Name
		}
	}

	userMap := map[int64]GiftCardUserBrief{}
	for i := 0; i < len(userIDs); i += 500 {
		end := i + 500
		if end > len(userIDs) {
			end = len(userIDs)
		}
		var users []struct {
			ID    int64
			Email string
		}
		_ = s.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", userIDs[i:end]).Scan(&users).Error
		for _, u := range users {
			userMap[u.ID] = GiftCardUserBrief{ID: u.ID, Email: u.Email}
		}
	}

	out := make([]GiftCardCodeDTO, 0, len(rows))
	for _, r := range rows {
		dto := GiftCardCodeDTO{
			GiftCardCode: r,
			TemplateName: tplNames[r.TemplateID],
		}
		if r.UserID != nil {
			if u, ok := userMap[*r.UserID]; ok {
				copyU := u
				dto.BoundUser = &copyU
			}
		}
		out = append(out, dto)
	}
	return out, total, nil
}

// UpdateCode updates a code's status, expires_at, or max_usage.
func (s *GiftCardService) UpdateCode(ctx context.Context, id int64, status *int, expiresAt *int64, maxUsage *int) error {
	updates := map[string]any{"updated_at": time.Now().Unix()}
	if status != nil {
		updates["status"] = *status
	}
	if expiresAt != nil {
		updates["expires_at"] = *expiresAt
	}
	if maxUsage != nil && *maxUsage >= 1 {
		updates["max_usage"] = *maxUsage
	}
	res := s.db.WithContext(ctx).Model(&model.GiftCardCode{}).Where("id = ?", id).Updates(updates)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Gift card code not found")
	}
	return nil
}

// ToggleCode enables or disables a gift card code.
func (s *GiftCardService) ToggleCode(ctx context.Context, id int64) (int, error) {
	var code model.GiftCardCode
	if err := s.db.WithContext(ctx).First(&code, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, ErrNotFound("Gift card code not found")
		}
		return 0, err
	}
	nextStatus := model.GiftCardCodeDisabled
	if code.Status == model.GiftCardCodeDisabled {
		if code.UsageCount >= code.MaxUsage {
			nextStatus = model.GiftCardCodeUsed
		} else {
			nextStatus = model.GiftCardCodeUnused
		}
	}
	if err := s.db.WithContext(ctx).Model(&model.GiftCardCode{}).Where("id = ?", id).Update("status", nextStatus).Error; err != nil {
		return 0, err
	}
	return nextStatus, nil
}

// DeleteCode deletes an unused gift card code.
func (s *GiftCardService) DeleteCode(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Delete(&model.GiftCardCode{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Gift card code not found")
	}
	return nil
}

// ExportCodes exports codes matching batchID (or templateID) as CSV or plain newline TXT.
func (s *GiftCardService) ExportCodes(ctx context.Context, batchID string, templateID *int64, asCSV bool) ([]byte, error) {
	q := s.db.WithContext(ctx).Model(&model.GiftCardCode{})
	if strings.TrimSpace(batchID) != "" {
		q = q.Where("batch_id = ?", strings.TrimSpace(batchID))
	}
	if templateID != nil && *templateID > 0 {
		q = q.Where("template_id = ?", *templateID)
	}
	var rows []model.GiftCardCode
	if err := q.Order("id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}

	if !asCSV {
		var b strings.Builder
		for _, r := range rows {
			b.WriteString(r.Code)
			b.WriteByte('\n')
		}
		return []byte(b.String()), nil
	}

	var buf bytes.Buffer
	buf.Write([]byte{0xEF, 0xBB, 0xBF})
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"code", "batch_id", "status", "usage_count", "max_usage", "expires_at"})
	for _, r := range rows {
		bid := ""
		if r.BatchID != nil {
			bid = *r.BatchID
		}
		exp := ""
		if r.ExpiresAt != nil {
			exp = strconv.FormatInt(*r.ExpiresAt, 10)
		}
		_ = w.Write([]string{
			r.Code, bid, strconv.Itoa(r.Status),
			strconv.Itoa(r.UsageCount), strconv.Itoa(r.MaxUsage), exp,
		})
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

// Preview validates a gift card code and previews eligible rewards for userID without redeeming.
func (s *GiftCardService) Preview(ctx context.Context, userID int64, rawCode string) (*GiftCardPreviewDTO, error) {
	codeStr := strings.ToUpper(strings.TrimSpace(rawCode))
	if codeStr == "" {
		return nil, ErrCardInvalid("Gift card code is required")
	}

	var code model.GiftCardCode
	if err := s.db.WithContext(ctx).Where("code = ?", codeStr).First(&code).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCardInvalid("Gift card code not found")
		}
		return nil, err
	}
	var tpl model.GiftCardTemplate
	if err := s.db.WithContext(ctx).First(&tpl, code.TemplateID).Error; err != nil {
		return nil, ErrCardInvalid("Gift card template not found")
	}
	var user model.User
	if err := s.db.WithContext(ctx).First(&user, userID).Error; err != nil {
		return nil, ErrNotFound("User not found")
	}

	now := time.Now().UTC()
	canRedeem := true
	reason := ""
	if err := s.validateRedeemTx(ctx, s.db, &code, &tpl, &user, now); err != nil {
		canRedeem = false
		reason = err.Error()
	}

	mult := calcFestivalMultiplier(tpl.SpecialConfig, now.Unix())
	var preview map[string]any
	if tpl.Type == model.GiftCardTypeMystery {
		preview = map[string]any{
			"mystery_box": true,
			"pool_size":   len(extractRandomRewards(tpl.Rewards)),
		}
	} else {
		preview = ApplyFestivalBonus(cloneAnyMap(tpl.Rewards), mult)
	}

	return &GiftCardPreviewDTO{
		Template: GiftCardTemplateBrief{
			ID:              tpl.ID,
			Name:            tpl.Name,
			Type:            tpl.Type,
			Description:     tpl.Description,
			ThemeColor:      tpl.ThemeColor,
			Icon:            tpl.Icon,
			BackgroundImage: tpl.BackgroundImage,
		},
		RewardPreview: preview,
		CanRedeem:     canRedeem,
		Reason:        reason,
		Multiplier:    mult,
	}, nil
}

// Redeem atomically redeems a gift card under fixed-order row locks (Code -> Template -> User -> Inviter),
// applies Mystery Box draw & whitelisted festival bonus, grants rewards, and records immutable usage.
func (s *GiftCardService) Redeem(ctx context.Context, userID int64, rawCode, ipAddr, userAgent string) (*GiftCardRedeemResult, error) {
	codeStr := strings.ToUpper(strings.TrimSpace(rawCode))
	if len(codeStr) < 8 || len(codeStr) > 32 {
		return nil, ErrCardInvalid("Invalid gift card code format")
	}

	var (
		res        GiftCardRedeemResult
		notifyUser bool
		oldGroupID *int64
	)
	now := time.Now().UTC()
	nowUnix := now.Unix()
	if s.trafficReset != nil && s.trafficReset.settings != nil {
		_, _ = s.trafficReset.settings.All(ctx)
	}

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Fixed lock order: GiftCardCode -> GiftCardTemplate -> User -> Inviter
		var code model.GiftCardCode
		if err := lockForUpdate(tx).Where("code = ?", codeStr).First(&code).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrCardInvalid("Gift card code not found")
			}
			return err
		}

		var tpl model.GiftCardTemplate
		if err := lockForUpdate(tx).First(&tpl, code.TemplateID).Error; err != nil {
			return ErrCardInvalid("Gift card template not found")
		}

		var user model.User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return ErrNotFound("User not found")
		}
		if user.GroupID != nil {
			g := *user.GroupID
			oldGroupID = &g
		}

		if err := s.validateRedeemTx(ctx, tx, &code, &tpl, &user, now); err != nil {
			return err
		}

		// Determine base rewards (Mystery Box rolls weighted random pool).
		baseRewards := cloneAnyMap(tpl.Rewards)
		if tpl.Type == model.GiftCardTypeMystery {
			drawn, err := drawWeightedReward(tpl.Rewards)
			if err != nil {
				return ErrCardInvalid(err.Error())
			}
			baseRewards = drawn
		}

		// Apply strictly whitelisted festival bonus multiplier.
		mult := calcFestivalMultiplier(tpl.SpecialConfig, nowUnix)
		finalRewards := ApplyFestivalBonus(baseRewards, mult)

		// Atomically claim the gift card code usage slot BEFORE mutating balances or plans,
		// preventing concurrent double-redemption even on SQLite where FOR UPDATE is a no-op.
		claimUpdates := map[string]any{
			"usage_count": gorm.Expr("usage_count + 1"),
			"user_id":     user.ID,
			"used_at":     nowUnix,
			"status": gorm.Expr(
				"CASE WHEN usage_count + 1 >= max_usage THEN ? ELSE ? END",
				model.GiftCardCodeUsed, model.GiftCardCodeUnused,
			),
			"updated_at": nowUnix,
		}
		if tpl.Type == model.GiftCardTypeMystery {
			claimUpdates["actual_rewards"] = model.JSONMap(finalRewards)
		}
		claimRes := tx.Model(&model.GiftCardCode{}).
			Where("id = ? AND status = ? AND usage_count < max_usage", code.ID, model.GiftCardCodeUnused).
			Updates(claimUpdates)
		if claimRes.Error != nil {
			return claimRes.Error
		}
		if claimRes.RowsAffected == 0 {
			return ErrCardInvalid("Gift card code has already been redeemed")
		}

		// Capture pre-redemption user plan info for audit log.
		var userLevelAtUse *int
		var planIDAtUse *int64
		if user.PlanID != nil {
			pid := *user.PlanID
			planIDAtUse = &pid
			var curPlan model.Plan
			if err := tx.First(&curPlan, pid).Error; err == nil && curPlan.Sort != nil {
				lv := *curPlan.Sort
				userLevelAtUse = &lv
			}
		}

		// Grant rewards to redeeming user.
		balanceDelta := mapInt64(finalRewards, "balance")
		if balanceDelta < 0 {
			balanceDelta = 0
		}
		if dev := mapInt(finalRewards, "device_limit"); dev > 0 {
			cur := 0
			if user.DeviceLimit != nil {
				cur = *user.DeviceLimit
			}
			next := cur + dev
			user.DeviceLimit = &next
			notifyUser = true
		}

		// Plan assignment (TYPE_PLAN or Mystery Box containing plan_id).
		assignedPlanID := mapInt64(finalRewards, "plan_id")
		var activePlan *model.Plan
		var transferDelta int64
		if assignedPlanID > 0 {
			var p model.Plan
			if err := tx.First(&p, assignedPlanID).Error; err != nil {
				return ErrCardInvalid("Reward plan no longer exists")
			}
			activePlan = &p
			user.PlanID = &p.ID
			user.GroupID = p.GroupID
			user.TransferEnable = p.TransferEnableBytes()
			user.SpeedLimit = p.SpeedLimit
			if user.DeviceLimit == nil {
				user.DeviceLimit = p.DeviceLimit
			}
			validityDays := mapInt(finalRewards, "plan_validity_days")
			if validityDays > 0 {
				exp := now.Add(time.Duration(validityDays) * 24 * time.Hour).Unix()
				user.ExpiredAt = &exp
			} else {
				user.ExpiredAt = nil // permanent
			}
			user.U = 0
			user.D = 0
			notifyUser = true
		} else {
			if addBytes := mapInt64(finalRewards, "transfer_enable"); addBytes > 0 {
				transferDelta = addBytes
				user.TransferEnable += addBytes
				notifyUser = true
			}
			if extDays := mapInt(finalRewards, "expire_days"); extDays > 0 && user.ExpiredAt != nil {
				base := nowUnix
				if *user.ExpiredAt > base {
					base = *user.ExpiredAt
				}
				nextExp := base + int64(extDays)*86400
				user.ExpiredAt = &nextExp
				notifyUser = true
			}
		}

		if mapBool(finalRewards, "reset_package") {
			if s.trafficReset != nil {
				if _, err := s.trafficReset.PerformResetTx(ctx, tx, &user, activePlan, model.ResetTypeManual, model.ResetSourceGiftCard, map[string]any{
					"gift_card_code_id": code.ID,
				}, now); err != nil {
					return err
				}
			} else {
				user.U, user.D = 0, 0
			}
			notifyUser = true
		}

		if s.trafficReset != nil && notifyUser {
			if activePlan == nil && user.PlanID != nil {
				var p model.Plan
				if err := tx.First(&p, *user.PlanID).Error; err == nil {
					activePlan = &p
				}
			}
			user.NextResetAt = s.trafficReset.CalcNextResetAt(ctx, &user, activePlan, now)
		}

		userUpdates := map[string]any{
			"plan_id":       user.PlanID,
			"group_id":      user.GroupID,
			"expired_at":    user.ExpiredAt,
			"speed_limit":   user.SpeedLimit,
			"device_limit":  user.DeviceLimit,
			"next_reset_at": user.NextResetAt,
			"u":             user.U,
			"d":             user.D,
			"updated_at":    nowUnix,
		}
		if balanceDelta > 0 {
			userUpdates["balance"] = gorm.Expr("balance + ?", balanceDelta)
		}
		if assignedPlanID > 0 {
			userUpdates["transfer_enable"] = user.TransferEnable
		} else if transferDelta > 0 {
			userUpdates["transfer_enable"] = gorm.Expr("transfer_enable + ?", transferDelta)
		}
		if err := tx.Model(&model.User{}).Where("id = ?", user.ID).Updates(userUpdates).Error; err != nil {
			return err
		}

		// Inviter share rewards (atomic additive SQL updates for balance & transfer_enable).
		var inviteRewards map[string]any
		inviteRate := mapFloat64(tpl.Rewards, "invite_reward_rate")
		if inviteRate <= 0 {
			inviteRate = mapFloat64(finalRewards, "invite_reward_rate")
		}
		if inviteRate > 0 && inviteRate <= 1 && user.InviteUserID != nil && *user.InviteUserID > 0 {
			var inviter model.User
			if err := lockForUpdate(tx).Select("id").First(&inviter, *user.InviteUserID).Error; err == nil {
				invBal := int64(math.Floor(float64(mapInt64(finalRewards, "balance")) * inviteRate))
				invBytes := int64(math.Floor(float64(mapInt64(finalRewards, "transfer_enable")) * inviteRate))
				if invBal > 0 || invBytes > 0 {
					inviteRewards = map[string]any{}
					invUpdates := map[string]any{"updated_at": nowUnix}
					if invBal > 0 {
						invUpdates["balance"] = gorm.Expr("balance + ?", invBal)
						inviteRewards["balance"] = invBal
					}
					if invBytes > 0 {
						invUpdates["transfer_enable"] = gorm.Expr("transfer_enable + ?", invBytes)
						inviteRewards["transfer_enable"] = invBytes
					}
					if err := tx.Model(&model.User{}).Where("id = ?", inviter.ID).Updates(invUpdates).Error; err != nil {
						return err
					}
				}
			}
		}

		// Insert immutable GiftCardUsage log.
		var ipPtr, uaPtr *string
		if strings.TrimSpace(ipAddr) != "" {
			v := truncateString(strings.TrimSpace(ipAddr), 45)
			ipPtr = &v
		}
		if strings.TrimSpace(userAgent) != "" {
			v := strings.TrimSpace(userAgent)
			uaPtr = &v
		}
		usage := model.GiftCardUsage{
			CodeID:            code.ID,
			TemplateID:        tpl.ID,
			UserID:            user.ID,
			InviteUserID:      user.InviteUserID,
			RewardsGiven:      model.JSONMap(finalRewards),
			InviteRewards:     model.JSONMap(inviteRewards),
			UserLevelAtUse:    userLevelAtUse,
			PlanIDAtUse:       planIDAtUse,
			MultiplierApplied: mult,
			IPAddress:         ipPtr,
			UserAgent:         uaPtr,
		}
		if err := tx.Create(&usage).Error; err != nil {
			return err
		}

		// Post-insert per-user limit guard (prevents concurrent redemptions across multiple codes from exceeding max_use_per_user).
		if maxPerUser := mapInt(tpl.Limits, "max_use_per_user"); maxPerUser > 0 {
			var postUsed int64
			if err := tx.Model(&model.GiftCardUsage{}).
				Where("template_id = ? AND user_id = ?", tpl.ID, user.ID).
				Count(&postUsed).Error; err != nil {
				return err
			}
			if int(postUsed) > maxPerUser {
				return ErrCardInvalid("You have reached the redemption limit for this gift card")
			}
		}

		res = GiftCardRedeemResult{
			TemplateName:      tpl.Name,
			RewardsGiven:      finalRewards,
			InviteRewards:     inviteRewards,
			MultiplierApplied: mult,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	if notifyUser {
		s.nodeSync.NotifyUserDelta(ctx, userID, "update", oldGroupID)
	}
	return &res, nil
}

// UserHistory returns paginated redemption history for a portal user (masking code after 8 chars).
func (s *GiftCardService) UserHistory(ctx context.Context, userID int64, page, perPage int) ([]GiftCardUsageDTO, int64, error) {
	return s.listUsages(ctx, &userID, nil, page, perPage, true)
}

// UserUsageDetail fetches a single usage record for a user, masking inviter email.
func (s *GiftCardService) UserUsageDetail(ctx context.Context, userID, usageID int64) (*GiftCardUsageDTO, error) {
	var u model.GiftCardUsage
	if err := s.db.WithContext(ctx).Where("id = ? AND user_id = ?", usageID, userID).First(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Usage record not found")
		}
		return nil, err
	}
	list, err := s.hydrateUsages(ctx, []model.GiftCardUsage{u}, true)
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}

// AdminUsages returns paginated redemption records across all users.
func (s *GiftCardService) AdminUsages(ctx context.Context, templateID, userID *int64, page, perPage int) ([]GiftCardUsageDTO, int64, error) {
	return s.listUsages(ctx, userID, templateID, page, perPage, false)
}

// AdminStats returns gift card usage statistics for the Operator Console.
func (s *GiftCardService) AdminStats(ctx context.Context, startDate, endDate *int64) (*GiftCardStatsDTO, error) {
	stats := &GiftCardStatsDTO{
		DailyUsages: []GiftCardDailyStat{},
		TypeStats:   []GiftCardTypeStat{},
	}
	_ = s.db.WithContext(ctx).Model(&model.GiftCardTemplate{}).Count(&stats.TotalTemplates).Error
	_ = s.db.WithContext(ctx).Model(&model.GiftCardCode{}).Count(&stats.TotalCodes).Error
	_ = s.db.WithContext(ctx).Model(&model.GiftCardCode{}).Where("status = ?", model.GiftCardCodeUnused).Count(&stats.UnusedCodes).Error
	_ = s.db.WithContext(ctx).Model(&model.GiftCardCode{}).Where("status = ?", model.GiftCardCodeUsed).Count(&stats.UsedCodes).Error

	uq := s.db.WithContext(ctx).Model(&model.GiftCardUsage{})
	if startDate != nil && *startDate > 0 {
		uq = uq.Where("created_at >= ?", *startDate)
	}
	if endDate != nil && *endDate > 0 {
		uq = uq.Where("created_at <= ?", *endDate)
	}
	_ = uq.Count(&stats.TotalUsages).Error

	var usages []model.GiftCardUsage
	_ = uq.Order("created_at ASC").Find(&usages).Error
	dayMap := map[string]int64{}
	tplUsageCount := map[int64]int64{}
	for _, u := range usages {
		day := time.Unix(u.CreatedAt, 0).UTC().Format("2006-01-02")
		dayMap[day]++
		tplUsageCount[u.TemplateID]++
	}
	for day, cnt := range dayMap {
		stats.DailyUsages = append(stats.DailyUsages, GiftCardDailyStat{Date: day, Count: cnt})
	}

	var tpls []model.GiftCardTemplate
	_ = s.db.WithContext(ctx).Select("id, type").Find(&tpls).Error
	typeMap := map[int]int64{}
	for _, t := range tpls {
		typeMap[t.Type] += tplUsageCount[t.ID]
	}
	for _, typ := range []int{model.GiftCardTypeGeneral, model.GiftCardTypePlan, model.GiftCardTypeMystery} {
		stats.TypeStats = append(stats.TypeStats, GiftCardTypeStat{Type: typ, Count: typeMap[typ]})
	}
	return stats, nil
}

// ApplyFestivalBonus scales ONLY strictly whitelisted reward quantity fields by mult.
// CRITICAL SECURITY/BUG FIX: plan_id and invite_reward_rate are NEVER modified!
func ApplyFestivalBonus(rewards map[string]any, mult float64) map[string]any {
	out := cloneAnyMap(rewards)
	if mult <= 1.0 {
		return out
	}
	for k := range festivalBonusWhitelist {
		raw, exists := out[k]
		if !exists || raw == nil {
			continue
		}
		if f, ok := anyToFloat64(raw); ok && f > 0 {
			out[k] = int64(math.Floor(f * mult))
		}
	}
	return out
}

func calcFestivalMultiplier(special model.JSONMap, nowUnix int64) float64 {
	if len(special) == 0 {
		return 1.0
	}
	bonus := mapFloat64(special, "festival_bonus")
	if bonus <= 1.0 {
		return 1.0
	}
	start := mapInt64(special, "start_time")
	end := mapInt64(special, "end_time")
	if start > 0 && nowUnix < start {
		return 1.0
	}
	if end > 0 && nowUnix > end {
		return 1.0
	}
	return math.Round(bonus*100) / 100
}

func (s *GiftCardService) validateRedeemTx(ctx context.Context, tx *gorm.DB, code *model.GiftCardCode, tpl *model.GiftCardTemplate, user *model.User, now time.Time) error {
	nowUnix := now.Unix()
	if !tpl.Status {
		return ErrCardInvalid("Gift card template is disabled")
	}
	if code.Status == model.GiftCardCodeDisabled {
		return ErrCardInvalid("Gift card code is disabled")
	}
	if code.Status == model.GiftCardCodeExpired || (code.ExpiresAt != nil && *code.ExpiresAt > 0 && *code.ExpiresAt <= nowUnix) {
		return ErrCardInvalid("Gift card code has expired")
	}
	if code.Status == model.GiftCardCodeUsed || code.UsageCount >= code.MaxUsage {
		return ErrCardInvalid("Gift card code has already been redeemed")
	}

	// Check type-specific user preconditions.
	switch tpl.Type {
	case model.GiftCardTypeGeneral:
		needsPlan := mapInt64(tpl.Rewards, "transfer_enable") > 0 ||
			mapInt(tpl.Rewards, "expire_days") > 0 ||
			mapBool(tpl.Rewards, "reset_package")
		if needsPlan && user.PlanID == nil {
			return ErrCardInvalid("An active subscription plan is required to redeem this gift card")
		}
	case model.GiftCardTypePlan:
		if user.IsActive(nowUnix) {
			return ErrCardInvalid("Plan gift cards can only be redeemed when you have no active plan")
		}
	case model.GiftCardTypeMystery:
		if len(extractRandomRewards(tpl.Rewards)) == 0 {
			return ErrCardInvalid("Mystery box reward pool is empty")
		}
	}

	// Check conditions JSON.
	if len(tpl.Conditions) > 0 {
		if mapBool(tpl.Conditions, "new_user_only") {
			maxDays := mapInt(tpl.Conditions, "new_user_max_days")
			if maxDays <= 0 {
				maxDays = 7
			}
			if nowUnix-user.CreatedAt > int64(maxDays)*86400 {
				return ErrCardInvalid("This gift card is only available to new accounts")
			}
		}
		if mapBool(tpl.Conditions, "paid_user_only") {
			var paidOrders int64
			if err := tx.WithContext(ctx).Model(&model.Order{}).
				Where("user_id = ? AND status = ?", user.ID, model.OrderStatusCompleted).
				Count(&paidOrders).Error; err != nil {
				return err
			}
			if paidOrders == 0 {
				return ErrCardInvalid("This gift card requires at least one completed order")
			}
		}
		if mapBool(tpl.Conditions, "require_invite") && (user.InviteUserID == nil || *user.InviteUserID <= 0) {
			return ErrCardInvalid("This gift card requires an invited account")
		}
		if allowedPlans := mapInt64Slice(tpl.Conditions, "allowed_plans"); len(allowedPlans) > 0 && user.PlanID != nil {
			matched := false
			for _, pid := range allowedPlans {
				if pid == *user.PlanID {
					matched = true
					break
				}
			}
			if !matched {
				return ErrCardInvalid("Your current plan is not eligible for this gift card")
			}
		}
	}

	// Check limits JSON (max_use_per_user, cooldown_hours).
	if len(tpl.Limits) > 0 {
		if maxPerUser := mapInt(tpl.Limits, "max_use_per_user"); maxPerUser > 0 {
			var usedByUser int64
			if err := tx.WithContext(ctx).Model(&model.GiftCardUsage{}).
				Where("template_id = ? AND user_id = ?", tpl.ID, user.ID).
				Count(&usedByUser).Error; err != nil {
				return err
			}
			if int(usedByUser) >= maxPerUser {
				return ErrCardInvalid("You have reached the redemption limit for this gift card")
			}
		}
		if cooldownHours := mapInt(tpl.Limits, "cooldown_hours"); cooldownHours > 0 {
			var last model.GiftCardUsage
			err := tx.WithContext(ctx).
				Where("template_id = ? AND user_id = ?", tpl.ID, user.ID).
				Order("created_at DESC").
				First(&last).Error
			if err == nil && nowUnix-last.CreatedAt < int64(cooldownHours)*3600 {
				return ErrCardInvalid("Gift card redemption cooldown has not elapsed")
			}
		}
	}

	return nil
}

func (s *GiftCardService) listUsages(ctx context.Context, userID, templateID *int64, page, perPage int, maskForUser bool) ([]GiftCardUsageDTO, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = database.DefaultPerPage
	}
	if perPage > database.AdminMaxPerPage {
		perPage = database.AdminMaxPerPage
	}
	q := s.db.WithContext(ctx).Model(&model.GiftCardUsage{})
	if userID != nil && *userID > 0 {
		q = q.Where("user_id = ?", *userID)
	}
	if templateID != nil && *templateID > 0 {
		q = q.Where("template_id = ?", *templateID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.GiftCardUsage
	if err := q.Order("id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	dtos, err := s.hydrateUsages(ctx, rows, maskForUser)
	return dtos, total, err
}

func (s *GiftCardService) hydrateUsages(ctx context.Context, rows []model.GiftCardUsage, maskForUser bool) ([]GiftCardUsageDTO, error) {
	if len(rows) == 0 {
		return []GiftCardUsageDTO{}, nil
	}
	codeSeen := map[int64]struct{}{}
	codeIDs := make([]int64, 0, len(rows))
	tplSeen := map[int64]struct{}{}
	tplIDs := make([]int64, 0, len(rows))
	userSeen := map[int64]struct{}{}
	userIDs := make([]int64, 0, len(rows)*2)
	for _, r := range rows {
		if _, ok := codeSeen[r.CodeID]; !ok {
			codeSeen[r.CodeID] = struct{}{}
			codeIDs = append(codeIDs, r.CodeID)
		}
		if _, ok := tplSeen[r.TemplateID]; !ok {
			tplSeen[r.TemplateID] = struct{}{}
			tplIDs = append(tplIDs, r.TemplateID)
		}
		if _, ok := userSeen[r.UserID]; !ok {
			userSeen[r.UserID] = struct{}{}
			userIDs = append(userIDs, r.UserID)
		}
		if r.InviteUserID != nil && *r.InviteUserID > 0 {
			if _, ok := userSeen[*r.InviteUserID]; !ok {
				userSeen[*r.InviteUserID] = struct{}{}
				userIDs = append(userIDs, *r.InviteUserID)
			}
		}
	}

	codeMap := map[int64]string{}
	for i := 0; i < len(codeIDs); i += 500 {
		end := i + 500
		if end > len(codeIDs) {
			end = len(codeIDs)
		}
		var codes []struct {
			ID   int64
			Code string
		}
		_ = s.db.WithContext(ctx).Model(&model.GiftCardCode{}).Select("id, code").Where("id IN ?", codeIDs[i:end]).Scan(&codes).Error
		for _, c := range codes {
			codeMap[c.ID] = c.Code
		}
	}

	tplMap := map[int64]string{}
	for i := 0; i < len(tplIDs); i += 500 {
		end := i + 500
		if end > len(tplIDs) {
			end = len(tplIDs)
		}
		var tpls []struct {
			ID   int64
			Name string
		}
		_ = s.db.WithContext(ctx).Model(&model.GiftCardTemplate{}).Select("id, name").Where("id IN ?", tplIDs[i:end]).Scan(&tpls).Error
		for _, t := range tpls {
			tplMap[t.ID] = t.Name
		}
	}

	emailMap := map[int64]string{}
	for i := 0; i < len(userIDs); i += 500 {
		end := i + 500
		if end > len(userIDs) {
			end = len(userIDs)
		}
		var users []struct {
			ID    int64
			Email string
		}
		_ = s.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", userIDs[i:end]).Scan(&users).Error
		for _, u := range users {
			emailMap[u.ID] = u.Email
		}
	}

	out := make([]GiftCardUsageDTO, 0, len(rows))
	for _, r := range rows {
		codeStr := codeMap[r.CodeID]
		if maskForUser {
			codeStr = maskGiftCode(codeStr)
		}
		invEmail := ""
		if r.InviteUserID != nil {
			invEmail = emailMap[*r.InviteUserID]
			if maskForUser && invEmail != "" {
				invEmail = crypto.MaskEmail(invEmail)
			}
		}
		dto := GiftCardUsageDTO{
			ID:                r.ID,
			CodeID:            r.CodeID,
			CodeMasked:        codeStr,
			TemplateID:        r.TemplateID,
			TemplateName:      tplMap[r.TemplateID],
			UserID:            r.UserID,
			InviteUserEmail:   invEmail,
			RewardsGiven:      map[string]any(r.RewardsGiven),
			InviteRewards:     map[string]any(r.InviteRewards),
			MultiplierApplied: r.MultiplierApplied,
			CreatedAt:         r.CreatedAt,
		}
		if !maskForUser {
			dto.UserEmail = emailMap[r.UserID]
		}
		out = append(out, dto)
	}
	return out, nil
}

func maskGiftCode(code string) string {
	if len(code) <= 8 {
		return code
	}
	return code[:8] + strings.Repeat("*", len(code)-8)
}

func extractRandomRewards(rewards map[string]any) []map[string]any {
	raw, ok := rewards["random_rewards"]
	if !ok || raw == nil {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		if typed, ok2 := raw.([]map[string]any); ok2 {
			return typed
		}
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func drawWeightedReward(rewards map[string]any) (map[string]any, error) {
	pool := extractRandomRewards(rewards)
	if len(pool) == 0 {
		return nil, errors.New("mystery box has no configured rewards")
	}
	totalWeight := int64(0)
	weights := make([]int64, len(pool))
	for i, item := range pool {
		w := mapInt64(item, "weight")
		if w <= 0 {
			w = 1
		}
		weights[i] = w
		totalWeight += w
	}
	n, err := rand.Int(rand.Reader, big.NewInt(totalWeight))
	if err != nil {
		return nil, err
	}
	roll := n.Int64()
	var acc int64
	selected := pool[len(pool)-1]
	for i, w := range weights {
		acc += w
		if roll < acc {
			selected = pool[i]
			break
		}
	}
	res := cloneAnyMap(selected)
	delete(res, "weight")
	return res, nil
}

func anyToFloat64(v any) (float64, bool) {
	switch typed := v.(type) {
	case float64:
		return typed, true
	case float32:
		return float64(typed), true
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case uint64:
		return float64(typed), true
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(typed), 64); err == nil {
			return f, true
		}
	}
	return 0, false
}

func mapInt64(m map[string]any, key string) int64 {
	if m == nil {
		return 0
	}
	if f, ok := anyToFloat64(m[key]); ok {
		return int64(f)
	}
	return 0
}

func mapInt(m map[string]any, key string) int {
	return int(mapInt64(m, key))
}

func mapFloat64(m map[string]any, key string) float64 {
	if m == nil {
		return 0
	}
	if f, ok := anyToFloat64(m[key]); ok {
		return f
	}
	return 0
}

func mapBool(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	switch v := m[key].(type) {
	case bool:
		return v
	case float64:
		return v != 0
	case int:
		return v != 0
	case string:
		return v == "1" || strings.EqualFold(v, "true")
	}
	return false
}

func mapInt64Slice(m map[string]any, key string) []int64 {
	if m == nil {
		return nil
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil
	}
	switch typed := raw.(type) {
	case []int64:
		return typed
	case []any:
		out := make([]int64, 0, len(typed))
		for _, item := range typed {
			if f, ok := anyToFloat64(item); ok {
				out = append(out, int64(f))
			}
		}
		return out
	default:
		_ = fmt.Sprint(typed)
		return nil
	}
}
