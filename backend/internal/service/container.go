package service

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"yabox/internal/config"
	"yabox/internal/model"
	"yabox/internal/payment"
	"yabox/pkg/cache"
	"yabox/pkg/mailer"
)

// Container wires all B2 domain services and payment drivers with injectable optional
// NodeSyncNotifier and AsyncDispatcher hooks for clean B3/B4 composition.
type Container struct {
	DB     *gorm.DB
	Cache  cache.Store
	Cfg    *config.Config
	Mailer mailer.Sender

	Setting         *SettingService
	Auth            *AuthService
	User            *UserService
	Plan            *PlanService
	Order           *OrderService
	Coupon          *CouponService
	GiftCard        *GiftCardService
	Invite          *InviteService
	Ticket          *TicketService
	Content         *ContentService
	TrafficReset    *TrafficResetService
	Stat            *StatService
	MailTemplate    *MailTemplateService
	Telegram        *TelegramService
	PluginExt       *PluginExtService
	Release         *ReleaseService
	PaymentRegistry *payment.Registry
	Payment         *payment.GatewayService

	nodeSync   NodeSyncNotifier
	dispatcher AsyncDispatcher
}

// NewContainer builds and cross-wires all B2 services.
func NewContainer(db *gorm.DB, cacheStore cache.Store, cfg *config.Config, mailSender mailer.Sender) *Container {
	if cfg == nil {
		cfg = config.Default()
	}
	if cacheStore == nil {
		cacheStore = cache.NewMemoryStore(cfg.Cache.Prefix)
	}
	if mailSender == nil {
		mailSender = mailer.NewSMTPMailer()
	}

	payReg := payment.NewRegistry()
	paySvc := payment.NewGatewayService(db, payReg)

	settingSvc := NewSettingService(db, cacheStore, cfg)
	mailTplSvc := NewMailTemplateService(db, cacheStore, settingSvc, mailSender)
	trafficResetSvc := NewTrafficResetService(db, cacheStore, settingSvc)
	authSvc := NewAuthService(db, cacheStore, cfg, settingSvc, mailTplSvc, trafficResetSvc)
	userSvc := NewUserService(db, settingSvc, authSvc, trafficResetSvc)
	planSvc := NewPlanService(db, settingSvc, trafficResetSvc)
	couponSvc := NewCouponService(db)
	orderSvc := NewOrderService(db, settingSvc, planSvc, couponSvc, paySvc, trafficResetSvc)
	giftCardSvc := NewGiftCardService(db, trafficResetSvc)
	ticketSvc := NewTicketService(db, cacheStore, settingSvc)
	inviteSvc := NewInviteService(db, settingSvc, ticketSvc)
	contentSvc := NewContentService(db, settingSvc)
	statSvc := NewStatService(db)
	telegramSvc := NewTelegramService(db, cfg, settingSvc, ticketSvc)
	pluginExtSvc := NewPluginExtService(db, cacheStore, payReg)
	releaseSvc := NewReleaseService(db, settingSvc, cfg)

	// Cross-wire internal B2 notifications (Ticket -> Telegram admin alert, Order paid -> Telegram admin alert).
	ticketSvc.SetAdminNotifier(func(ctx context.Context, text string) {
		telegramSvc.NotifyAdmins(ctx, text)
	})
	orderSvc.SetPaidHook(func(ctx context.Context, o *model.Order) {
		if o == nil || o.TotalAmount <= 0 {
			return
		}
		msg := fmt.Sprintf("Order Paid #%s\nAmount: %.2f %s",
			o.TradeNo, float64(o.TotalAmount)/100.0, settingSvc.GetString(ctx, "currency", "CNY"))
		telegramSvc.NotifyAdmins(ctx, msg)
	})

	return &Container{
		DB:              db,
		Cache:           cacheStore,
		Cfg:             cfg,
		Mailer:          mailSender,
		Setting:         settingSvc,
		Auth:            authSvc,
		User:            userSvc,
		Plan:            planSvc,
		Order:           orderSvc,
		Coupon:          couponSvc,
		GiftCard:        giftCardSvc,
		Invite:          inviteSvc,
		Ticket:          ticketSvc,
		Content:         contentSvc,
		TrafficReset:    trafficResetSvc,
		Stat:            statSvc,
		MailTemplate:    mailTplSvc,
		Telegram:        telegramSvc,
		PluginExt:       pluginExtSvc,
		Release:         releaseSvc,
		PaymentRegistry: payReg,
		Payment:         paySvc,
		nodeSync:        NoopNodeSyncNotifier{},
		dispatcher:      NoopAsyncDispatcher{},
	}
}

// SetNodeSync injects a NodeSyncNotifier (e.g. B3's nodesvc.NodeSyncService) into all services that mutate user/plan state.
func (c *Container) SetNodeSync(n NodeSyncNotifier) {
	if n == nil {
		n = NoopNodeSyncNotifier{}
	}
	c.nodeSync = n
	c.Auth.SetNodeSync(n)
	c.User.SetNodeSync(n)
	c.Plan.SetNodeSync(n)
	c.Order.SetNodeSync(n)
	c.GiftCard.SetNodeSync(n)
	c.TrafficReset.SetNodeSync(n)
}

// SetAsyncDispatcher injects an AsyncDispatcher (e.g. scheduler.WorkerPool) into all services sending async notifications.
func (c *Container) SetAsyncDispatcher(d AsyncDispatcher) {
	if d == nil {
		d = NoopAsyncDispatcher{}
	}
	c.dispatcher = d
	c.Auth.SetAsyncDispatcher(d)
	c.User.SetAsyncDispatcher(d)
	c.Order.SetAsyncDispatcher(d)
	c.Ticket.SetAsyncDispatcher(d)
	c.Telegram.SetAsyncDispatcher(d)
}

// NodeSync returns the currently injected NodeSyncNotifier.
func (c *Container) NodeSync() NodeSyncNotifier {
	return c.nodeSync
}

// AsyncDispatcher returns the currently injected AsyncDispatcher.
func (c *Container) AsyncDispatcher() AsyncDispatcher {
	return c.dispatcher
}
