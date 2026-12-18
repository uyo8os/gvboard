package tasks

import (
	"context"
	"fmt"
	"html"
	"time"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"gvboard/internal/cache"
	"gvboard/internal/database"
	"gvboard/internal/model"
	"gvboard/internal/subscription"
	"gvboard/internal/telegram"
)

// 流量重置方式（v2_plan.reset_traffic_method，为空时使用设置项 reset_traffic_method）。
const (
	ResetMonthFirstDay = 0 // 每月 1 日
	ResetExpireDay     = 1 // 每月到期日
	ResetNever         = 2 // 不重置
	ResetYearFirstDay  = 3 // 每年 1 月 1 日
	ResetExpireYear    = 4 // 每年到期日
)

// resetLockTTL 流量重置锁的有效期（与原项目一致为 300 秒），期间暂停写入流量。
const resetLockTTL = 300 * time.Second

var (
	resetRetries    = 3
	resetRetryDelay = 5 * time.Second
)

// ResetTraffic 按套餐的重置方式清零已用流量（原项目 reset:traffic，每天 0:00），返回重置的订阅数。
// 只处理未到期的周期订阅（一次性套餐与已到期的订阅不重置）。修复原项目全局设置为"每年 1 月 1 日"时
// 同时执行"每年到期日"重置的问题（决策 D54）。
func (s *Service) ResetTraffic(ctx context.Context) (int64, error) {
	lockKey := s.Cache.KeyOf(cache.KeyTrafficResetLock, nil)
	if err := s.Cache.Set(ctx, lockKey, 1, resetLockTTL).Err(); err != nil {
		return 0, err
	}
	defer s.Cache.Del(context.WithoutCancel(ctx), lockKey)

	var plans []model.Plan
	if err := s.DB.WithContext(ctx).Select("id", "reset_traffic_method").Find(&plans).Error; err != nil {
		return 0, err
	}
	byMethod := map[int][]int64{}
	global := int(s.Settings.Int("reset_traffic_method"))
	for _, p := range plans {
		m := global
		if p.ResetTrafficMethod != nil {
			m = *p.ResetTrafficMethod
		}
		byMethod[m] = append(byMethod[m], p.ID)
	}
	now := s.now()
	var total int64
	for _, m := range []int{ResetMonthFirstDay, ResetExpireDay, ResetYearFirstDay, ResetExpireYear} {
		if len(byMethod[m]) == 0 {
			continue
		}
		n, err := s.resetPlans(ctx, m, byMethod[m], now)
		total += n
		if err != nil {
			s.notifyResetFailed(ctx, now, err)
			return total, err
		}
	}
	return total, nil
}

// resetPlans 原日历只处理未启用当前个人排期的订阅。写入时再次检查排期和到期日。
func (s *Service) resetPlans(ctx context.Context, method int, planIDs []int64, now time.Time) (int64, error) {
	active := func(tx *gorm.DB) *gorm.DB {
		return tx.Model(&model.Subscription{}).Where("plan_id IN ? AND expired_at > ?", planIDs, now.Unix()).
			Where("(traffic_reset_anchor_at = 0 OR traffic_reset_method <> ? OR traffic_reset_plan_id <> plan_id)", method)
	}
	if method == ResetMonthFirstDay || method == ResetYearFirstDay {
		if now.Day() != 1 || (method == ResetYearFirstDay && now.Month() != time.January) {
			return 0, nil
		}
		return s.resetWhere(ctx, active)
	}
	var total int64
	var batch []model.Subscription
	err := active(s.DB.WithContext(ctx)).Select("id", "plan_id", "expired_at").FindInBatches(&batch, 1000, func(_ *gorm.DB, _ int) error {
		var keys [][]any
		for i := range batch {
			sub := &batch[i]
			if subscription.DailyDue(sub, method, now) {
				keys = append(keys, []any{sub.ID, *sub.PlanID, *sub.ExpiredAt})
			}
		}
		if len(keys) == 0 {
			return nil
		}
		n, err := s.resetWhere(ctx, func(tx *gorm.DB) *gorm.DB {
			return active(tx).Where("(id,plan_id,expired_at) IN ?", keys)
		})
		total += n
		return err
	}).Error
	return total, err
}

const personalBatch = 100

// 每轮固定截止时间，按到期索引续扫。即使缓存丢失，订阅上的条件更新也能防止重复重置。
type resetCursor struct{ Until, At, ID int64 }

// ResetPersonal 只扫描到期索引，不设置影响节点写入的全局重置锁。
// 条件更新一次推进到当前时间之后，停机漏过的边界不会连续发放流量。
func (s *Service) ResetPersonal(ctx context.Context) error {
	now := s.now()
	db := s.DB.WithContext(ctx)
	key := s.Cache.Key("traffic:personal:cursor")
	var cursor resetCursor
	if _, err := s.Cache.GetJSON(ctx, key, &cursor); err != nil {
		return err
	}
	if cursor.Until == 0 || cursor.Until > now.Unix() {
		cursor = resetCursor{Until: now.Unix()}
	}
	var rows []model.Subscription
	due := db.Where("traffic_reset_at > 0 AND traffic_reset_at <= ?", cursor.Until)
	if cursor.At > 0 {
		due = due.Where("(traffic_reset_at > ? OR (traffic_reset_at = ? AND id > ?))", cursor.At, cursor.At, cursor.ID)
	}
	if err := due.Order("traffic_reset_at, id").Limit(personalBatch).Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		if cursor.At > 0 {
			return s.Cache.Del(ctx, key).Err()
		}
		return nil
	}
	ids := map[int64]bool{}
	var planIDs []int64
	for _, sub := range rows {
		if sub.PlanID != nil && !ids[*sub.PlanID] {
			ids[*sub.PlanID] = true
			planIDs = append(planIDs, *sub.PlanID)
		}
	}
	var plans []model.Plan
	if err := db.Select("id", "reset_traffic_method").Where("id IN ?", planIDs).Find(&plans).Error; err != nil {
		return err
	}
	methods := map[int64]int{}
	global := int(s.Settings.Int("reset_traffic_method"))
	for _, p := range plans {
		methods[p.ID] = global
		if p.ResetTrafficMethod != nil {
			methods[p.ID] = *p.ResetTrafficMethod
		}
	}

	var firstErr error
	deadline := time.Now().Add(2 * time.Second)
	for i := range rows {
		sub := &rows[i]
		if err := s.resetOne(ctx, sub, methods, now); err != nil && firstErr == nil {
			firstErr = err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		cursor.At, cursor.ID = sub.ResetAt, sub.ID
		if i+1 == len(rows) && len(rows) < personalBatch {
			if err := s.Cache.Del(ctx, key).Err(); err != nil {
				return err
			}
			return firstErr
		}
		if time.Now().After(deadline) {
			break
		}
	}
	if err := s.Cache.SetJSON(ctx, key, cursor, 24*time.Hour); err != nil {
		return err
	}
	return firstErr
}

func (s *Service) resetOne(ctx context.Context, sub *model.Subscription, methods map[int64]int, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	method, exists := methods[sub.ResetPlanID]
	query := subscription.Snapshot(s.DB.WithContext(ctx), sub)
	// 失效、改套餐或改规则时清理旧排期，不触碰流量。
	if !exists || !subscription.Personal(sub, method) || sub.ExpiredAt == nil || *sub.ExpiredAt <= now.Unix() {
		return query.UpdateColumns(subscription.ScheduleValues(model.TrafficSchedule{})).Error
	}
	sc := sub.TrafficSchedule
	if !subscription.ValidSchedule(sc, now.Location()) {
		return fmt.Errorf("订阅 %d 的个人重置排期无效", sub.ID)
	}
	if sc.ResetAt > now.Unix() {
		return nil
	}
	subscription.MovePast(&sc, now)
	values := map[string]any{"traffic_reset_at": sc.ResetAt}
	if subscription.NextResetAt(sub, nil, int64(method), now) != nil {
		query = query.Where("bonus_traffic = ? AND transfer_enable = ?", sub.BonusTraffic, sub.TransferEnable)
		values["transfer_enable"] = max(sub.TransferEnable-sub.BonusTraffic, 0)
		values["bonus_traffic"], values["u"], values["d"] = 0, 0, 0
	}
	return query.UpdateColumns(values).Error
}

// resetWhere 清零已用流量，遇到死锁或序列化失败时最多重试 3 次（与原项目一致）。
func (s *Service) resetWhere(ctx context.Context, scope func(tx *gorm.DB) *gorm.DB) (int64, error) {
	var err error
	for attempt := 1; ; attempt++ {
		var n int64
		err = s.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if err := scope(tx).Where("bonus_traffic > 0").UpdateColumn("transfer_enable", subscription.RevokeBonusExpr()).Error; err != nil {
				return err
			}
			// 每日任务已排除有效的个人排期，清除旧套餐或旧规则的残留。
			values := subscription.ScheduleValues(model.TrafficSchedule{})
			values["u"], values["d"], values["bonus_traffic"] = 0, 0, 0
			res := scope(tx).UpdateColumns(values)
			n = res.RowsAffected
			return res.Error
		})
		if err == nil {
			return n, nil
		}
		if attempt >= resetRetries || !database.IsRetryable(err) {
			return 0, err
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(resetRetryDelay):
		}
	}
}

// notifyResetFailed 流量重置失败时通知管理员（原项目 sendMessageWithAdmin）。
func (s *Service) notifyResetFailed(ctx context.Context, now time.Time, err error) {
	s.log().Error("用户流量重置失败", zap.Error(err))
	if s.Notify == nil {
		return
	}
	s.Notify.NotifyAdmins(ctx, telegram.TopicAlert, false, func(locale string) string {
		return s.tr(locale, "telegram.reset_failed", map[string]any{
			"time": now.Format("2006/01/02 15:04:05"), "error": html.EscapeString(fmt.Sprint(err)),
		})
	})
}
