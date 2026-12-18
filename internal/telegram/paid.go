package telegram

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"gorm.io/gorm"

	"gvboard/internal/cache"
	"gvboard/internal/i18n"
	"gvboard/internal/model"
	"gvboard/internal/order"
	"gvboard/internal/scheduler"
)

// paidNotifyDelay 收款后超过该时间仍未开通时，管理员收款通知附带未开通提醒（决策 D97）。
const paidNotifyDelay = 5 * time.Minute

// NotifyPaidUser 仅在支付平台确认收款时通知用户，管理员通知由订单结算流程处理。
func (s *Service) NotifyPaidUser(ctx context.Context, o *model.Order) {
	params := i18n.Params{"amount": money(o.TotalAmount), "trade_no": code(o.TradeNo)}
	s.NotifyUser(ctx, o.UserID, NotifyOrder, func(locale string) string { return s.T(locale, "telegram.paid_user", params) })
}

// 旧版待通知集合中只存网关订单号。其他路径保留实际结算方式，补单即使自填回调单号也能正确识别。
var pendingMethods = [...]order.Settlement{order.SettlementGateway, order.SettlementCheckout, order.SettlementManual, order.SettlementRestore}

func pendingMember(method order.Settlement, tradeNo string) string {
	if method == order.SettlementGateway {
		return tradeNo
	}
	return string(method) + ":" + tradeNo
}

func parsePending(member string) (order.Settlement, string) {
	if prefix, no, ok := strings.Cut(member, ":"); ok {
		for _, method := range pendingMethods {
			if method != order.SettlementGateway && string(method) == prefix {
				return method, no
			}
		}
	}
	return order.SettlementGateway, member
}

// OnOrderSettled 先登记，开通成功后再通知管理员，以便使用更新后的到期时间。
func (s *Service) OnOrderSettled(ctx context.Context, tradeNo string, method order.Settlement) {
	if !s.Enabled() {
		return
	}
	if method == order.SettlementAutoRenew {
		// 自动续费在同一事务中完成扣款与开通，没有后续开通任务。
		s.notifyPaidAdmin(ctx, tradeNo, method, false)
		return
	}
	err := s.Cache.ZAdd(ctx, s.Cache.KeyOf(cache.KeyPaidNotifyPending, nil),
		redis.Z{Score: float64(time.Now().Unix()), Member: pendingMember(method, tradeNo)}).Err()
	if err != nil {
		s.log().Warn("记录待发送的订单通知失败，改为立即发送", zap.Error(err))
		s.notifyPaidAdmin(ctx, tradeNo, method, false)
	}
}

// OnOrderOpened 开通与定时补发共用 ZREM 抢占同一条记录，只有移除成功者发送。
func (s *Service) OnOrderOpened(ctx context.Context, o *model.Order) {
	key := s.Cache.KeyOf(cache.KeyPaidNotifyPending, nil)
	pipe := s.Cache.Pipeline()
	var removed [len(pendingMethods)]*redis.IntCmd
	for i, method := range pendingMethods {
		removed[i] = pipe.ZRem(ctx, key, pendingMember(method, o.TradeNo))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		s.log().Warn("取出待发送的订单通知失败", zap.String("trade_no", o.TradeNo), zap.Error(err))
		return
	}
	for i, cmd := range removed {
		if cmd.Val() > 0 {
			s.notifyPaidAdmin(ctx, o.TradeNo, pendingMethods[i], true)
			return
		}
	}
}

// PaidNotifyJob 每分钟补发收款通知：订单已开通（收款与开通几乎同时发生时可能漏发）或收款超过 paidNotifyDelay 仍未开通。
func (s *Service) PaidNotifyJob() scheduler.Job {
	return scheduler.Job{
		Name: "telegram_paid_notify", Spec: "* * * * *", NoOverlap: true,
		Run: func(ctx context.Context) error { return s.flushPaidNotify(ctx, time.Now()) },
	}
}

func (s *Service) flushPaidNotify(ctx context.Context, now time.Time) error {
	key := s.Cache.KeyOf(cache.KeyPaidNotifyPending, nil)
	items, err := s.Cache.ZRangeWithScores(ctx, key, 0, 199).Result()
	if err != nil {
		return err
	}
	for _, z := range items {
		member, _ := z.Member.(string)
		method, no := parsePending(member)
		var status []int
		if err := s.DB.WithContext(ctx).Model(&model.Order{}).Where("trade_no = ?", no).Limit(1).Pluck("status", &status).Error; err != nil {
			return err
		}
		gone := len(status) == 0
		late := now.Sub(time.Unix(int64(z.Score), 0)) >= paidNotifyDelay
		if !gone && !late && status[0] != model.OrderStatusCompleted {
			continue
		}
		removed, err := s.Cache.ZRem(ctx, key, member).Result()
		if err != nil {
			return err
		}
		if removed > 0 && !gone {
			s.notifyPaidAdmin(ctx, no, method, true)
		}
	}
	return nil
}

// paidInfo 管理员收款通知中与语言无关的内容。email、telegram 已是 HTML，其余为原文。
type paidInfo struct {
	order                            model.Order
	email, inviter, registered, plan string
	payment, channel, coupon         string
	expired, telegram, callbackNo    string
	today                            int64
	unopened, longTerm               bool
}

// notifyPaidAdmin 发送管理员收款通知。checkOpened 为 true 时，订单仍未开通会附带提醒。
func (s *Service) notifyPaidAdmin(ctx context.Context, tradeNo string, method order.Settlement, checkOpened bool) {
	if !s.Enabled() {
		return
	}
	p, err := s.paidInfo(ctx, tradeNo, method == order.SettlementGateway)
	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			s.log().Error("查询收款通知内容失败", zap.String("trade_no", tradeNo), zap.Error(err))
		}
		return
	}
	p.unopened = checkOpened && p.order.Status != model.OrderStatusCompleted
	s.NotifyAdmins(ctx, TopicOrder, false, func(locale string) string { return s.paidText(locale, p, method) })
}

func (s *Service) paidInfo(ctx context.Context, tradeNo string, loadGateway bool) (*paidInfo, error) {
	db := s.DB.WithContext(ctx)
	p := &paidInfo{registered: "-"}
	if err := db.Where("trade_no = ?", tradeNo).Take(&p.order).Error; err != nil {
		return nil, err
	}
	o := &p.order
	var u model.User
	if err := db.Select("id", "email", "invite_user_id", "telegram_id", "created_at").Where("id = ?", o.UserID).Take(&u).Error; err != nil &&
		!errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	p.email = "<code>" + esc(u.Email) + "</code>"
	if u.CreatedAt > 0 {
		p.registered = time.Unix(u.CreatedAt, 0).Format(time.DateTime)
	}
	if u.TelegramID != nil {
		id := strconv.FormatInt(*u.TelegramID, 10)
		p.telegram = `<a href="tg://user?id=` + id + `">` + id + `</a>`
	}
	pluck := func(table, column string, id int64) (string, error) {
		var v []string
		if err := db.Table(table).Where("id = ?", id).Limit(1).Pluck(column, &v).Error; err != nil || len(v) == 0 {
			return "", err
		}
		return v[0], nil
	}
	var err error
	if u.InviteUserID != nil {
		if p.inviter, err = pluck("v2_user", "email", *u.InviteUserID); err != nil {
			return nil, err
		}
	}
	if o.Period != order.PeriodDeposit && o.PlanID > 0 {
		if p.plan, err = pluck("v2_plan", "name", o.PlanID); err != nil {
			return nil, err
		}
	}
	if loadGateway && o.PaymentID != nil {
		if p.payment, err = pluck("v2_payment", "name", *o.PaymentID); err != nil {
			return nil, err
		}
		if p.channel, err = pluck("v2_payment", "payment", *o.PaymentID); err != nil {
			return nil, err
		}
	}
	if o.CouponID != nil {
		if p.coupon, err = pluck("v2_coupon", "code", *o.CouponID); err != nil {
			return nil, err
		}
	}
	if o.CallbackNo != nil {
		p.callbackNo = *o.CallbackNo
	}
	if o.Period != order.PeriodDeposit && o.Status == model.OrderStatusCompleted && o.SubscriptionID != nil {
		var sub model.Subscription
		if err := db.Select("id", "expired_at").Where("id = ?", *o.SubscriptionID).Take(&sub).Error; err != nil &&
			!errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if sub.ID != 0 {
			if sub.ExpiredAt == nil {
				p.longTerm = true
			} else {
				p.expired = time.Unix(*sub.ExpiredAt, 0).Format(time.DateTime)
			}
		}
	}
	y, m, d := time.Now().Date()
	from := time.Date(y, m, d, 0, 0, 0, 0, time.Local).Unix()
	err = db.Model(&model.Order{}).Where("paid_at >= ? AND status NOT IN (0, 2)", from).
		Select("COALESCE(SUM(total_amount), 0)").Scan(&p.today).Error
	if err != nil {
		return nil, err
	}
	return p, nil
}

// OnCommissionTransferred 仅由佣金划转事务提交后触发，普通零元充值不能据金额判定为划转。
func (s *Service) OnCommissionTransferred(ctx context.Context, tradeNo string) {
	if !s.Enabled() {
		return
	}
	p, err := s.paidInfo(ctx, tradeNo, false)
	if err != nil {
		s.log().Error("查询佣金划转通知内容失败", zap.String("trade_no", tradeNo), zap.Error(err))
		return
	}
	if p.order.SurplusAmount == nil || *p.order.SurplusAmount <= 0 {
		return
	}
	s.NotifyAdmins(ctx, TopicOrder, false, func(locale string) string {
		params := s.paidParams(locale, p)
		params["amount"] = money(*p.order.SurplusAmount)
		return s.T(locale, "telegram.commission_transferred", params)
	})
}

func (s *Service) paidParams(locale string, p *paidInfo) i18n.Params {
	inviter, telegram := code(p.inviter), p.telegram
	if inviter == "" {
		inviter = esc(s.T(locale, "telegram.none", nil))
	}
	if telegram == "" {
		telegram = esc(s.T(locale, "telegram.not_bound", nil))
	}
	return i18n.Params{
		"email": p.email, "trade_no": code(p.order.TradeNo), "inviter": inviter,
		"registered": p.registered, "telegram": telegram, "today": money(p.today),
	}
}

// paidText 按结算途径描述金额。余额、折抵及佣金划转不作为新增收款。
func (s *Service) paidText(locale string, p *paidInfo, method order.Settlement) string {
	t := func(key string) string { return s.T(locale, key, nil) }
	o := &p.order
	or := func(v, fallback string) string {
		if v == "" {
			return fallback
		}
		return v
	}
	plan := esc(p.plan)
	if o.Period == order.PeriodDeposit {
		plan = esc(t("Deposit"))
	}
	expired := "-"
	if p.longTerm {
		expired = esc(t("Long-term"))
	} else if p.expired != "" {
		expired = p.expired
	}
	headline, amount := "telegram.received", o.TotalAmount
	manual := method == order.SettlementManual || method == order.SettlementRestore
	switch method {
	case order.SettlementManual:
		headline = "telegram.manual_order"
	case order.SettlementRestore:
		headline = "telegram.restored_order"
	case order.SettlementAutoRenew:
		headline = "telegram.auto_renewed"
		if o.BalanceAmount != nil {
			amount = *o.BalanceAmount
		}
	case order.SettlementCheckout:
		headline = "telegram.zero_order"
		if o.BalanceAmount != nil && *o.BalanceAmount > 0 {
			headline, amount = "telegram.balance_paid", *o.BalanceAmount
		}
	}

	params := s.paidParams(locale, p)
	params["headline"] = s.T(locale, headline, i18n.Params{"amount": money(amount)})
	params["type"] = esc(t("telegram.order_type_" + strconv.Itoa(o.Type)))
	params["plan"] = or(plan, "-")
	params["period"] = esc(periodName(t, o.Period))
	params["expired"] = expired
	params["gateway"], params["source"], params["callback"] = "", "", ""
	if method == order.SettlementGateway {
		params["gateway"] = s.T(locale, "telegram.gateway", i18n.Params{
			"payment": or(esc(p.payment), "-"), "channel": or(esc(p.channel), "-"),
		}) + "\n"
	}
	if !manual && method != order.SettlementAutoRenew {
		params["source"] = "\n" + s.T(locale, "telegram.order_source", i18n.Params{"source": esc(s.sourceText(locale, o.Source))})
	}
	if method == order.SettlementGateway || (method == order.SettlementRestore && p.callbackNo != "manual_restore") {
		params["callback"] = "\n" + s.T(locale, "telegram.callback_no", i18n.Params{"callback_no": or(code(p.callbackNo), "-")})
	}
	var details strings.Builder
	addAmount := func(key string, cents *int64) {
		if cents != nil && *cents > 0 {
			details.WriteString(s.T(locale, key, i18n.Params{"amount": money(*cents)}))
			details.WriteByte('\n')
		}
	}
	if method == order.SettlementGateway || manual {
		addAmount("telegram.balance_applied", o.BalanceAmount)
	}
	addAmount("telegram.discount_applied", o.DiscountAmount)
	addAmount("telegram.surplus_applied", o.SurplusAmount)
	addAmount("telegram.refunded", o.RefundAmount)
	params["details"] = details.String()
	params["coupon"] = or(code(p.coupon), esc(t("telegram.none")))
	text := s.T(locale, "telegram.paid_admin", params)
	if p.unopened {
		warning := "telegram.paid_admin_unopened"
		if method != order.SettlementGateway {
			warning = "telegram.settled_unopened"
		}
		text = t(warning) + "\n\n" + text
	}
	return text
}

// sourceText 下单来源的显示文案。
func (s *Service) sourceText(locale, src string) string {
	switch {
	case strings.HasPrefix(src, order.SourceWeb):
		return strings.TrimPrefix(src, order.SourceWeb)
	case strings.HasPrefix(src, order.SourceClient):
		return s.T(locale, "telegram.source_client", i18n.Params{"name": strings.TrimPrefix(src, order.SourceClient)})
	case src == order.SourceTelegram:
		return s.T(locale, "telegram.source_bot", nil)
	case src == "":
		return s.T(locale, "telegram.unknown", nil)
	}
	return src
}

// code 非空时包成 <code>（已转义）。
func code(v string) string {
	if v == "" {
		return ""
	}
	return "<code>" + esc(v) + "</code>"
}
