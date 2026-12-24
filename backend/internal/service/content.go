package service

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"

	"yabox/internal/model"
)

var accessBlockRegex = regexp.MustCompile(`(?is)<!--\s*access\s+start\s*-->(.*?)<!--\s*access\s+end\s*-->`)

// SaveNoticeInput carries admin notice create/update payload.
type SaveNoticeInput struct {
	ID      *int64   `json:"id,omitempty"`
	Title   string   `json:"title"`
	Content string   `json:"content"`
	Show    bool     `json:"show"`
	ImgURL  *string  `json:"img_url"`
	Tags    []string `json:"tags"`
}

// SaveKnowledgeInput carries admin knowledge base article create/update payload.
type SaveKnowledgeInput struct {
	ID       *int64 `json:"id,omitempty"`
	Language string `json:"language"`
	Category string `json:"category"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Show     bool   `json:"show"`
}

// KnowledgeItemBrief is the summarized article entry in grouped user docs.
type KnowledgeItemBrief struct {
	ID        int64  `json:"id"`
	Title     string `json:"title"`
	UpdatedAt int64  `json:"updated_at"`
}

// KnowledgeCategoryGroup groups articles under a category label.
type KnowledgeCategoryGroup struct {
	Category string               `json:"category"`
	Items    []KnowledgeItemBrief `json:"items"`
}

// ContentService manages site notices/bulletins and multi-language knowledge base articles.
type ContentService struct {
	db       *gorm.DB
	settings *SettingService
}

func NewContentService(db *gorm.DB, settings *SettingService) *ContentService {
	return &ContentService{db: db, settings: settings}
}

// --- Notices ---

// ListNotices returns paginated notices (visibleOnly=true for User Portal, false for Admin Console).
func (s *ContentService) ListNotices(ctx context.Context, visibleOnly bool, page, perPage int) ([]model.Notice, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 || perPage > 100 {
		perPage = 20
	}
	q := s.db.WithContext(ctx).Model(&model.Notice{})
	if visibleOnly {
		q = q.Where("show = ?", true)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.Notice
	if err := q.Order("COALESCE(sort, 0) ASC, id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// SaveNotice creates or updates a notice (preserving tags such as "popup").
func (s *ContentService) SaveNotice(ctx context.Context, input SaveNoticeInput) (*model.Notice, error) {
	if strings.TrimSpace(input.Title) == "" || strings.TrimSpace(input.Content) == "" {
		return nil, ErrValidation("Title and content are required", map[string]string{
			"title":   "required",
			"content": "required",
		})
	}
	if input.ID != nil && *input.ID > 0 {
		var existing model.Notice
		if err := s.db.WithContext(ctx).First(&existing, *input.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrNotFound("Notice not found")
			}
			return nil, err
		}
		existing.Title = strings.TrimSpace(input.Title)
		existing.Content = input.Content
		existing.Show = input.Show
		existing.ImgURL = input.ImgURL
		existing.Tags = model.StringSlice(input.Tags)
		if err := s.db.WithContext(ctx).Save(&existing).Error; err != nil {
			return nil, err
		}
		return &existing, nil
	}

	n := model.Notice{
		Title:   strings.TrimSpace(input.Title),
		Content: input.Content,
		Show:    input.Show,
		ImgURL:  input.ImgURL,
		Tags:    model.StringSlice(input.Tags),
	}
	if err := s.db.WithContext(ctx).Create(&n).Error; err != nil {
		return nil, err
	}
	return &n, nil
}

// ToggleNotice flips Notice.Show and returns the new value.
func (s *ContentService) ToggleNotice(ctx context.Context, id int64) (bool, error) {
	var n model.Notice
	if err := s.db.WithContext(ctx).First(&n, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, ErrNotFound("Notice not found")
		}
		return false, err
	}
	next := !n.Show
	if err := s.db.WithContext(ctx).Model(&model.Notice{}).Where("id = ?", id).Update("show", next).Error; err != nil {
		return false, err
	}
	return next, nil
}

// DeleteNotice deletes a notice by ID.
func (s *ContentService) DeleteNotice(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Delete(&model.Notice{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Notice not found")
	}
	return nil
}

// ReorderNotices updates notice sort order.
func (s *ContentService) ReorderNotices(ctx context.Context, ids []int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, id := range ids {
			if err := tx.Model(&model.Notice{}).Where("id = ?", id).Update("sort", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// --- Knowledge Base ---

// ListKnowledgeAdmin returns all knowledge base articles for Operator Console with optional filters.
func (s *ContentService) ListKnowledgeAdmin(ctx context.Context, lang, category, keyword string) ([]model.Knowledge, error) {
	q := s.db.WithContext(ctx).Model(&model.Knowledge{})
	if l := strings.TrimSpace(lang); l != "" {
		q = q.Where("language = ?", l)
	}
	if c := strings.TrimSpace(category); c != "" {
		q = q.Where("category = ?", c)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + strings.ToLower(kw) + "%"
		q = q.Where("LOWER(title) LIKE ? OR LOWER(body) LIKE ?", like, like)
	}
	var rows []model.Knowledge
	if err := q.Order("COALESCE(sort, 0) ASC, id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListKnowledgeForUser returns published articles grouped by category in stable sort order.
func (s *ContentService) ListKnowledgeForUser(ctx context.Context, lang, keyword string) ([]KnowledgeCategoryGroup, error) {
	q := s.db.WithContext(ctx).Model(&model.Knowledge{}).Where("show = ?", true)
	if l := strings.TrimSpace(lang); l != "" {
		q = q.Where("language = ?", l)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		like := "%" + strings.ToLower(kw) + "%"
		q = q.Where("LOWER(title) LIKE ? OR LOWER(body) LIKE ? OR LOWER(category) LIKE ?", like, like, like)
	}
	var rows []model.Knowledge
	if err := q.Order("COALESCE(sort, 0) ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}

	groupIndex := map[string]int{}
	groups := make([]KnowledgeCategoryGroup, 0)
	for _, r := range rows {
		idx, ok := groupIndex[r.Category]
		if !ok {
			idx = len(groups)
			groupIndex[r.Category] = idx
			groups = append(groups, KnowledgeCategoryGroup{
				Category: r.Category,
				Items:    make([]KnowledgeItemBrief, 0),
			})
		}
		groups[idx].Items = append(groups[idx].Items, KnowledgeItemBrief{
			ID:        r.ID,
			Title:     r.Title,
			UpdatedAt: r.UpdatedAt,
		})
	}
	return groups, nil
}

// GetCategories returns distinct knowledge base categories (fixing upstream broken getCategory route!).
func (s *ContentService) GetCategories(ctx context.Context, lang string, visibleOnly bool) ([]string, error) {
	q := s.db.WithContext(ctx).Model(&model.Knowledge{})
	if visibleOnly {
		q = q.Where("show = ?", true)
	}
	if l := strings.TrimSpace(lang); l != "" {
		q = q.Where("language = ?", l)
	}
	var categories []string
	if err := q.Distinct("category").Order("category ASC").Pluck("category", &categories).Error; err != nil {
		return nil, err
	}
	return categories, nil
}

// GetKnowledgeByID fetches raw article for admin editing.
func (s *ContentService) GetKnowledgeByID(ctx context.Context, id int64) (*model.Knowledge, error) {
	var k model.Knowledge
	if err := s.db.WithContext(ctx).First(&k, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Article not found")
		}
		return nil, err
	}
	return &k, nil
}

// GetKnowledgeDetailForUser fetches a published article and renders access-control blocks and variables.
func (s *ContentService) GetKnowledgeDetailForUser(ctx context.Context, id int64, user *model.User) (*model.Knowledge, error) {
	var k model.Knowledge
	if err := s.db.WithContext(ctx).Where("id = ? AND show = ?", id, true).First(&k).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound("Article not found")
		}
		return nil, err
	}
	k.Body = s.RenderKnowledgeBody(ctx, k.Body, user)
	return &k, nil
}

// RenderKnowledgeBody processes <!--access start-->...<!--access end--> blocks and dynamic placeholders
// ({{subscribe_url}}, {{subscribeUrl}}, {{site_name}}, {{siteName}}, {{urlEncodeSubscribeUrl}},
// {{safeBase64SubscribeUrl}}, {{subscribeToken}}).
func (s *ContentService) RenderKnowledgeBody(ctx context.Context, body string, user *model.User) string {
	hasAccess := user != nil && user.IsActive(time.Now().Unix())
	rendered := accessBlockRegex.ReplaceAllStringFunc(body, func(match string) string {
		if !hasAccess {
			return ""
		}
		sub := accessBlockRegex.FindStringSubmatch(match)
		if len(sub) >= 2 {
			return sub[1]
		}
		return ""
	})

	siteName := ""
	subToken := ""
	subURL := ""
	if s.settings != nil {
		siteName = s.settings.EffectiveBrandName(ctx)
	}
	if user != nil {
		subToken = user.Token
		if s.settings != nil {
			subURL = s.settings.SubscribeURL(ctx, user.Token)
		}
	}
	encodedSubURL := url.QueryEscape(subURL)
	safeB64 := base64.URLEncoding.EncodeToString([]byte(subURL))

	replacer := strings.NewReplacer(
		"{{siteName}}", siteName,
		"{{site_name}}", siteName,
		"{{subscribeUrl}}", subURL,
		"{{subscribe_url}}", subURL,
		"{{urlEncodeSubscribeUrl}}", encodedSubURL,
		"{{url_encode_subscribe_url}}", encodedSubURL,
		"{{safeBase64SubscribeUrl}}", safeB64,
		"{{safe_base64_subscribe_url}}", safeB64,
		"{{subscribeToken}}", subToken,
		"{{subscribe_token}}", subToken,
	)
	return replacer.Replace(rendered)
}

// SaveKnowledge creates or updates a knowledge base article.
func (s *ContentService) SaveKnowledge(ctx context.Context, input SaveKnowledgeInput) (*model.Knowledge, error) {
	if strings.TrimSpace(input.Language) == "" || strings.TrimSpace(input.Category) == "" || strings.TrimSpace(input.Title) == "" {
		return nil, ErrValidation("Language, category, and title are required", map[string]string{
			"language": "required",
			"category": "required",
			"title":    "required",
		})
	}
	if input.ID != nil && *input.ID > 0 {
		var existing model.Knowledge
		if err := s.db.WithContext(ctx).First(&existing, *input.ID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, ErrNotFound("Article not found")
			}
			return nil, err
		}
		existing.Language = truncateString(strings.TrimSpace(input.Language), 5)
		existing.Category = strings.TrimSpace(input.Category)
		existing.Title = strings.TrimSpace(input.Title)
		existing.Body = input.Body
		existing.Show = input.Show
		if err := s.db.WithContext(ctx).Save(&existing).Error; err != nil {
			return nil, err
		}
		return &existing, nil
	}

	k := model.Knowledge{
		Language: truncateString(strings.TrimSpace(input.Language), 5),
		Category: strings.TrimSpace(input.Category),
		Title:    strings.TrimSpace(input.Title),
		Body:     input.Body,
		Show:     input.Show,
	}
	if err := s.db.WithContext(ctx).Create(&k).Error; err != nil {
		return nil, err
	}
	return &k, nil
}

// ToggleKnowledge flips Knowledge.Show and returns the new state.
func (s *ContentService) ToggleKnowledge(ctx context.Context, id int64) (bool, error) {
	var k model.Knowledge
	if err := s.db.WithContext(ctx).First(&k, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, ErrNotFound("Article not found")
		}
		return false, err
	}
	next := !k.Show
	if err := s.db.WithContext(ctx).Model(&model.Knowledge{}).Where("id = ?", id).Update("show", next).Error; err != nil {
		return false, err
	}
	return next, nil
}

// DeleteKnowledge deletes a knowledge base article by ID.
func (s *ContentService) DeleteKnowledge(ctx context.Context, id int64) error {
	res := s.db.WithContext(ctx).Delete(&model.Knowledge{}, id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound("Article not found")
	}
	return nil
}

// ReorderKnowledge updates sort order of knowledge base articles.
func (s *ContentService) ReorderKnowledge(ctx context.Context, ids []int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for i, id := range ids {
			if err := tx.Model(&model.Knowledge{}).Where("id = ?", id).Update("sort", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
}
