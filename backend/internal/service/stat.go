package service

import (
	"context"
	"math"
	"strconv"
	"time"

	"gorm.io/gorm"

	"yabox/internal/database"
	"yabox/internal/model"
)

// DashboardOverviewDTO holds the live KPI cards for Operator Console GET /metrics/overview.
type DashboardOverviewDTO struct {
	TodayIncome         int64   `json:"today_income"`
	YesterdayIncome     int64   `json:"yesterday_income"`
	TodayIncomeGrowth   float64 `json:"today_income_growth"`
	MonthIncome         int64   `json:"month_income"`
	LastMonthIncome     int64   `json:"last_month_income"`
	MonthIncomeGrowth   float64 `json:"month_income_growth"`
	TodayNewUsers       int64   `json:"today_new_users"`
	MonthNewUsers       int64   `json:"month_new_users"`
	TotalUsers          int64   `json:"total_users"`
	PendingOrders       int64   `json:"pending_orders"`
	OpenTickets         int64   `json:"open_tickets"`
	OnlineUsers         int64   `json:"online_users"`
	CommissionPending   int64   `json:"commission_pending"`
}

// OrderChartPoint represents one daily point on the Operator Console revenue/order chart.
type OrderChartPoint struct {
	Date            string `json:"date"`
	RecordAt        int64  `json:"record_at"`
	PaidTotal       int64  `json:"paid_total"`
	PaidCount       int64  `json:"paid_count"`
	CommissionTotal int64  `json:"commission_total"`
	CommissionCount int64  `json:"commission_count"`
	OrderTotal      int64  `json:"order_total"`
	OrderCount      int64  `json:"order_count"`
	RegisterCount   int64  `json:"register_count"`
}

// OrderChartDTO returns daily chart series plus summary totals.
type OrderChartDTO struct {
	Points          []OrderChartPoint `json:"points"`
	PaidTotal       int64             `json:"paid_total"`
	PaidCount       int64             `json:"paid_count"`
	CommissionTotal int64             `json:"commission_total"`
	CommissionCount int64             `json:"commission_count"`
}

// TrafficRankItem represents a date-window-filtered node or user traffic ranking entry.
type TrafficRankItem struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Type       string  `json:"type,omitempty"` // server protocol type for node rank
	U          int64   `json:"u"`
	D          int64   `json:"d"`
	Total      int64   `json:"total"`
	PrevTotal  int64   `json:"prev_total"`
	GrowthRate float64 `json:"growth_rate"`
}

// StatService computes live dashboard KPIs, daily v2_stat rollups, revenue charts,
// date-window-filtered server & user traffic rankings, user traffic logs, and log pruning.
type StatService struct {
	db  *gorm.DB
	loc *time.Location
}

func NewStatService(db *gorm.DB) *StatService {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.UTC
	}
	return &StatService{db: db, loc: loc}
}

func (s *StatService) SetLocation(loc *time.Location) {
	if loc != nil {
		s.loc = loc
	}
}

// GetOverview returns live dashboard KPIs with period-over-period growth rates.
func (s *StatService) GetOverview(ctx context.Context, now time.Time) (*DashboardOverviewDTO, error) {
	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	nowLocal := now.In(loc)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	yesterdayStart := todayStart.AddDate(0, 0, -1)
	monthStart := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)
	lastMonthStart := monthStart.AddDate(0, -1, 0)

	dto := &DashboardOverviewDTO{}

	dto.TodayIncome = s.sumPaidIncome(ctx, todayStart.Unix(), now.Unix()+1)
	dto.YesterdayIncome = s.sumPaidIncome(ctx, yesterdayStart.Unix(), todayStart.Unix())
	dto.TodayIncomeGrowth = calcGrowthPercent(dto.TodayIncome, dto.YesterdayIncome)

	dto.MonthIncome = s.sumPaidIncome(ctx, monthStart.Unix(), now.Unix()+1)
	dto.LastMonthIncome = s.sumPaidIncome(ctx, lastMonthStart.Unix(), monthStart.Unix())
	dto.MonthIncomeGrowth = calcGrowthPercent(dto.MonthIncome, dto.LastMonthIncome)

	_ = s.db.WithContext(ctx).Model(&model.User{}).Where("created_at >= ?", todayStart.Unix()).Count(&dto.TodayNewUsers).Error
	_ = s.db.WithContext(ctx).Model(&model.User{}).Where("created_at >= ?", monthStart.Unix()).Count(&dto.MonthNewUsers).Error
	_ = s.db.WithContext(ctx).Model(&model.User{}).Count(&dto.TotalUsers).Error

	_ = s.db.WithContext(ctx).Model(&model.Order{}).Where("status = ?", model.OrderStatusPending).Count(&dto.PendingOrders).Error
	_ = s.db.WithContext(ctx).Model(&model.Order{}).
		Where("status = ? AND commission_status = ? AND commission_balance > 0", model.OrderStatusCompleted, model.CommissionStatusPending).
		Count(&dto.CommissionPending).Error
	_ = s.db.WithContext(ctx).Model(&model.Ticket{}).Where("status = ?", model.TicketStatusOpen).Count(&dto.OpenTickets).Error

	onlineCutoff := now.Unix() - 600
	_ = s.db.WithContext(ctx).Model(&model.User{}).
		Where("t >= ? OR COALESCE(online_count, 0) > 0", onlineCutoff).
		Count(&dto.OnlineUsers).Error

	return dto, nil
}

// RollupDailyStats aggregates a full calendar day [dayStart, dayStart+24h) into v2_stat.
func (s *StatService) RollupDailyStats(ctx context.Context, day time.Time) (*model.Stat, error) {
	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	dLocal := day.In(loc)
	dayStart := time.Date(dLocal.Year(), dLocal.Month(), dLocal.Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	startUnix := dayStart.Unix()
	endUnix := dayEnd.Unix()

	var orderAgg struct {
		Count int64
		Total int64
	}
	_ = s.db.WithContext(ctx).Model(&model.Order{}).
		Select("COUNT(*) as count, COALESCE(SUM(total_amount), 0) as total").
		Where("created_at >= ? AND created_at < ?", startUnix, endUnix).
		Scan(&orderAgg).Error

	var paidAgg struct {
		Count int64
		Total int64
	}
	_ = s.db.WithContext(ctx).Model(&model.Order{}).
		Select("COUNT(*) as count, COALESCE(SUM(total_amount), 0) as total").
		Where("status = ? AND paid_at >= ? AND paid_at < ?", model.OrderStatusCompleted, startUnix, endUnix).
		Scan(&paidAgg).Error

	var commAgg struct {
		Count int64
		Total int64
	}
	_ = s.db.WithContext(ctx).Model(&model.CommissionLog{}).
		Select("COUNT(*) as count, COALESCE(SUM(get_amount), 0) as total").
		Where("created_at >= ? AND created_at < ?", startUnix, endUnix).
		Scan(&commAgg).Error

	var regCount, inviteCount int64
	_ = s.db.WithContext(ctx).Model(&model.User{}).
		Where("created_at >= ? AND created_at < ?", startUnix, endUnix).
		Count(&regCount).Error
	_ = s.db.WithContext(ctx).Model(&model.User{}).
		Where("created_at >= ? AND created_at < ? AND invite_user_id IS NOT NULL", startUnix, endUnix).
		Count(&inviteCount).Error

	var transferBytes int64
	_ = s.db.WithContext(ctx).Model(&model.StatServer{}).
		Select("COALESCE(SUM(u + d), 0)").
		Where("record_at >= ? AND record_at < ?", startUnix, endUnix).
		Scan(&transferBytes).Error

	stat := &model.Stat{
		RecordAt:          startUnix,
		RecordType:        model.StatRecordDay,
		OrderCount:        orderAgg.Count,
		OrderTotal:        orderAgg.Total,
		CommissionCount:   commAgg.Count,
		CommissionTotal:   commAgg.Total,
		PaidCount:         paidAgg.Count,
		PaidTotal:         paidAgg.Total,
		RegisterCount:     regCount,
		InviteCount:       inviteCount,
		TransferUsedTotal: strconv.FormatInt(transferBytes, 10),
	}

	if err := database.Upsert(
		s.db.WithContext(ctx),
		[]string{"record_at"},
		[]string{"record_type", "order_count", "order_total", "commission_count", "commission_total",
			"paid_count", "paid_total", "register_count", "invite_count", "transfer_used_total", "updated_at"},
		stat,
	); err != nil {
		return nil, err
	}
	return stat, nil
}

// GetOrderChart returns daily revenue/order/commission time-series from v2_stat across [startDate, endDate].
func (s *StatService) GetOrderChart(ctx context.Context, startDate, endDate time.Time) (*OrderChartDTO, error) {
	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	start := time.Date(startDate.In(loc).Year(), startDate.In(loc).Month(), startDate.In(loc).Day(), 0, 0, 0, 0, loc)
	end := time.Date(endDate.In(loc).Year(), endDate.In(loc).Month(), endDate.In(loc).Day(), 23, 59, 59, 0, loc)

	var rows []model.Stat
	if err := s.db.WithContext(ctx).
		Where("record_type = ? AND record_at >= ? AND record_at <= ?", model.StatRecordDay, start.Unix(), end.Unix()).
		Order("record_at ASC").
		Find(&rows).Error; err != nil {
		return nil, err
	}

	dto := &OrderChartDTO{Points: make([]OrderChartPoint, 0, len(rows))}
	for _, r := range rows {
		pt := OrderChartPoint{
			Date:            time.Unix(r.RecordAt, 0).In(loc).Format("2006-01-02"),
			RecordAt:        r.RecordAt,
			PaidTotal:       r.PaidTotal,
			PaidCount:       r.PaidCount,
			CommissionTotal: r.CommissionTotal,
			CommissionCount: r.CommissionCount,
			OrderTotal:      r.OrderTotal,
			OrderCount:      r.OrderCount,
			RegisterCount:   r.RegisterCount,
		}
		dto.Points = append(dto.Points, pt)
		dto.PaidTotal += r.PaidTotal
		dto.PaidCount += r.PaidCount
		dto.CommissionTotal += r.CommissionTotal
		dto.CommissionCount += r.CommissionCount
	}
	return dto, nil
}

// GetServerTrafficRank ranks nodes strictly within [startTime, endTime] (fixing upstream unfiltered withSum bug!)
// and computes period-over-period growth against the immediately preceding window of equal length.
func (s *StatService) GetServerTrafficRank(ctx context.Context, startTime, endTime int64, limit int) ([]TrafficRankItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if endTime <= startTime {
		endTime = time.Now().Unix()
		startTime = endTime - 86400
	}

	var currentRows []struct {
		ServerID   int64
		ServerType string
		U          int64
		D          int64
		Total      int64
	}
	if err := s.db.WithContext(ctx).Model(&model.StatServer{}).
		Select("server_id, server_type, COALESCE(SUM(u), 0) as u, COALESCE(SUM(d), 0) as d, COALESCE(SUM(u + d), 0) as total").
		Where("record_at >= ? AND record_at <= ?", startTime, endTime).
		Group("server_id, server_type").
		Order("total DESC").
		Limit(limit).
		Scan(&currentRows).Error; err != nil {
		return nil, err
	}
	if len(currentRows) == 0 {
		return []TrafficRankItem{}, nil
	}

	serverIDs := make([]int64, 0, len(currentRows))
	for _, r := range currentRows {
		serverIDs = append(serverIDs, r.ServerID)
	}

	// Lookup previous window totals strictly within [prevStart, startTime).
	span := endTime - startTime
	prevStart := startTime - span
	prevTotals := map[int64]int64{}
	var prevRows []struct {
		ServerID int64
		Total    int64
	}
	_ = s.db.WithContext(ctx).Model(&model.StatServer{}).
		Select("server_id, COALESCE(SUM(u + d), 0) as total").
		Where("server_id IN ? AND record_at >= ? AND record_at < ?", serverIDs, prevStart, startTime).
		Group("server_id").
		Scan(&prevRows).Error
	for _, r := range prevRows {
		prevTotals[r.ServerID] = r.Total
	}

	nameMap := map[int64]string{}
	var servers []struct {
		ID   int64
		Name string
	}
	_ = s.db.WithContext(ctx).Model(&model.Server{}).Select("id, name").Where("id IN ?", serverIDs).Scan(&servers).Error
	for _, srv := range servers {
		nameMap[srv.ID] = srv.Name
	}

	out := make([]TrafficRankItem, 0, len(currentRows))
	for _, r := range currentRows {
		prev := prevTotals[r.ServerID]
		out = append(out, TrafficRankItem{
			ID:         r.ServerID,
			Name:       nameMap[r.ServerID],
			Type:       r.ServerType,
			U:          r.U,
			D:          r.D,
			Total:      r.Total,
			PrevTotal:  prev,
			GrowthRate: calcGrowthPercent(r.Total, prev),
		})
	}
	return out, nil
}

// GetUserTrafficRank ranks users strictly within [startTime, endTime] with period-over-period growth.
func (s *StatService) GetUserTrafficRank(ctx context.Context, startTime, endTime int64, limit int) ([]TrafficRankItem, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	if endTime <= startTime {
		endTime = time.Now().Unix()
		startTime = endTime - 86400
	}

	var currentRows []struct {
		UserID int64
		U      int64
		D      int64
		Total  int64
	}
	if err := s.db.WithContext(ctx).Model(&model.StatUser{}).
		Select("user_id, COALESCE(SUM(u), 0) as u, COALESCE(SUM(d), 0) as d, COALESCE(SUM(u + d), 0) as total").
		Where("record_at >= ? AND record_at <= ?", startTime, endTime).
		Group("user_id").
		Order("total DESC").
		Limit(limit).
		Scan(&currentRows).Error; err != nil {
		return nil, err
	}
	if len(currentRows) == 0 {
		return []TrafficRankItem{}, nil
	}

	userIDs := make([]int64, 0, len(currentRows))
	for _, r := range currentRows {
		userIDs = append(userIDs, r.UserID)
	}

	span := endTime - startTime
	prevStart := startTime - span
	prevTotals := map[int64]int64{}
	var prevRows []struct {
		UserID int64
		Total  int64
	}
	_ = s.db.WithContext(ctx).Model(&model.StatUser{}).
		Select("user_id, COALESCE(SUM(u + d), 0) as total").
		Where("user_id IN ? AND record_at >= ? AND record_at < ?", userIDs, prevStart, startTime).
		Group("user_id").
		Scan(&prevRows).Error
	for _, r := range prevRows {
		prevTotals[r.UserID] = r.Total
	}

	emailMap := map[int64]string{}
	var users []struct {
		ID    int64
		Email string
	}
	_ = s.db.WithContext(ctx).Model(&model.User{}).Select("id, email").Where("id IN ?", userIDs).Scan(&users).Error
	for _, u := range users {
		emailMap[u.ID] = u.Email
	}

	out := make([]TrafficRankItem, 0, len(currentRows))
	for _, r := range currentRows {
		prev := prevTotals[r.UserID]
		out = append(out, TrafficRankItem{
			ID:         r.UserID,
			Name:       emailMap[r.UserID],
			U:          r.U,
			D:          r.D,
			Total:      r.Total,
			PrevTotal:  prev,
			GrowthRate: calcGrowthPercent(r.Total, prev),
		})
	}
	return out, nil
}

// GetUserTrafficLogs returns up to days (default 30) of daily traffic records for a portal user.
func (s *StatService) GetUserTrafficLogs(ctx context.Context, userID int64, days int) ([]model.StatUser, error) {
	if days <= 0 || days > 90 {
		days = 30
	}
	cutoff := time.Now().AddDate(0, 0, -days).Unix()
	var rows []model.StatUser
	err := s.db.WithContext(ctx).
		Where("user_id = ? AND record_at >= ?", userID, cutoff).
		Order("record_at DESC, id DESC").
		Find(&rows).Error
	return rows, err
}

// GetAdminUserTrafficLogs returns paginated user traffic logs for Operator Console.
func (s *StatService) GetAdminUserTrafficLogs(ctx context.Context, userID *int64, page, perPage int) ([]model.StatUser, int64, error) {
	if page < 1 {
		page = 1
	}
	if perPage < 1 {
		perPage = database.DefaultPerPage
	}
	if perPage > database.AdminMaxPerPage {
		perPage = database.AdminMaxPerPage
	}
	q := s.db.WithContext(ctx).Model(&model.StatUser{})
	if userID != nil && *userID > 0 {
		q = q.Where("user_id = ?", *userID)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.StatUser
	if err := q.Order("record_at DESC, id DESC").Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// PruneOldLogs deletes expired stat, audit, mail, and machine load history rows.
func (s *StatService) PruneOldLogs(ctx context.Context, now time.Time) error {
	statCutoff := now.AddDate(0, -2, 0).Unix()
	auditCutoff := now.AddDate(0, -3, 0).Unix()
	mailCutoff := now.AddDate(0, -1, 0).Unix()
	loadCutoff := now.Add(-24 * time.Hour).Unix()

	if err := s.db.WithContext(ctx).Where("record_at < ?", statCutoff).Delete(&model.StatUser{}).Error; err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Where("record_at < ?", statCutoff).Delete(&model.StatServer{}).Error; err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Where("created_at < ?", auditCutoff).Delete(&model.AdminAuditLog{}).Error; err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Where("created_at < ?", mailCutoff).Delete(&model.MailLog{}).Error; err != nil {
		return err
	}
	if err := s.db.WithContext(ctx).Where("recorded_at < ?", loadCutoff).Delete(&model.ServerMachineLoadHistory{}).Error; err != nil {
		return err
	}
	return nil
}

func (s *StatService) sumPaidIncome(ctx context.Context, startUnix, endUnix int64) int64 {
	var total int64
	_ = s.db.WithContext(ctx).Model(&model.Order{}).
		Select("COALESCE(SUM(total_amount), 0)").
		Where("status = ? AND paid_at >= ? AND paid_at < ?", model.OrderStatusCompleted, startUnix, endUnix).
		Scan(&total).Error
	return total
}

func calcGrowthPercent(current, previous int64) float64 {
	if previous == 0 {
		if current > 0 {
			return 100
		}
		return 0
	}
	pct := (float64(current-previous) / float64(previous)) * 100
	return math.Round(pct*100) / 100
}
