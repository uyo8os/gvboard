package subscription

import (
	"time"

	"gvboard/internal/model"
)

// 流量重置方式（套餐 reset_traffic_method，为空时使用系统设置）。
const (
	ResetMonthFirstDay = 0 // 每月 1 日
	ResetExpireDay     = 1 // 按到期日每月重置
	ResetNever         = 2 // 不重置
	ResetYearFirstDay  = 3 // 每年 1 月 1 日
	ResetYearExpireDay = 4 // 按到期日每年重置
)

// ResetMethod 套餐的重置方式，套餐未设置时使用系统设置 global。
func ResetMethod(plan *model.Plan, global int64) int {
	if plan != nil && plan.ResetTrafficMethod != nil {
		return *plan.ResetTrafficMethod
	}
	return int(global)
}

// active 是否有可计算重置日的有效期（与原项目一致：一次性套餐与已到期均不计算）。
func active(sub *model.Subscription, now time.Time) bool {
	return sub.PlanID != nil && sub.ExpiredAt != nil && *sub.ExpiredAt > now.Unix()
}

// boundary 在原始日历上求严格晚于 after 的边界，再按累计作废秒数平移。
// 不从上次裁剪后的日期续推，避免 1 月 31 日经过二月后永久变成 28 日。
func boundary(method int, anchor, offset int64, after time.Time) int64 {
	loc := after.Location()
	nominal := time.Unix(after.Unix()+offset, 0).In(loc)
	a := time.Unix(anchor, 0).In(loc)
	y, m, d := nominal.Year(), nominal.Month(), 1
	step := time.Month(1)
	switch method {
	case ResetExpireDay:
		d = a.Day()
	case ResetYearFirstDay:
		m, step = time.January, 12
	case ResetYearExpireDay:
		m, d, step = a.Month(), a.Day(), 12
	case ResetMonthFirstDay:
	default:
		return 0
	}
	for {
		last := time.Date(y, m+1, 0, 0, 0, 0, 0, loc).Day()
		candidate := time.Date(y, m, min(d, last), 0, 0, 0, 0, loc)
		if candidate.After(nominal) {
			return candidate.Unix() - offset
		}
		m += step
	}
}

func Personal(sub *model.Subscription, method int) bool {
	return sub.PlanID != nil && sub.ResetAnchor > 0 && sub.ResetPlanID == *sub.PlanID && sub.ResetMethod == method && method != ResetNever
}

// ValidSchedule 校验游标确实落在原日历平移后的边界，异常数据不能触发清零。
func ValidSchedule(sc model.TrafficSchedule, loc *time.Location) bool {
	const maxUnix = 253402300799
	if sc.ResetAnchor <= 0 || sc.ResetAnchor > maxUnix || sc.ResetAt <= 0 || sc.ResetAt > maxUnix || sc.ResetOffset < 0 || sc.ResetOffset > maxUnix-sc.ResetAt {
		return false
	}
	return boundary(sc.ResetMethod, sc.ResetAnchor, sc.ResetOffset, time.Unix(sc.ResetAt-1, 0).In(loc)) == sc.ResetAt
}

// 非个人排期从到期日的本地零点确定锚点，与原有每日任务一致。
func schedule(sub *model.Subscription, method int, now time.Time) model.TrafficSchedule {
	if Personal(sub, method) {
		return sub.TrafficSchedule
	}
	exp := time.Unix(*sub.ExpiredAt, 0).In(now.Location())
	anchor := time.Date(exp.Year(), exp.Month(), exp.Day(), 0, 0, 0, 0, now.Location()).Unix()
	return model.TrafficSchedule{ResetAnchor: anchor, ResetAt: boundary(method, anchor, 0, now), ResetPlanID: *sub.PlanID, ResetMethod: method}
}

func validReset(method int, at, expire int64) bool {
	// 按到期日每月重置沿用最后 25 天保护，不给尾段额外流量。
	return at > 0 && at < expire && (method != ResetExpireDay || expire-at > 25*86400)
}

// NextResetAt 返回下一次实际清零时间。个人排期已到但尚未执行时保留原时间，防止重复提前。
func NextResetAt(sub *model.Subscription, plan *model.Plan, global int64, now time.Time) *int64 {
	if !active(sub, now) {
		return nil
	}
	method := ResetMethod(plan, global)
	if Personal(sub, method) && !ValidSchedule(sub.TrafficSchedule, now.Location()) {
		return nil
	}
	at := schedule(sub, method, now).ResetAt
	if !validReset(method, at, *sub.ExpiredAt) {
		return nil
	}
	return &at
}

// ResetDay 兼容原接口，精确时间以 next_reset_at 为准。
func ResetDay(sub *model.Subscription, plan *model.Plan, global int64, now time.Time) *int {
	at := NextResetAt(sub, plan, global, now)
	if at == nil {
		return nil
	}
	days := int(max(*at-now.Unix(), 0) / 86400)
	return &days
}

func CycleEnd(sub *model.Subscription, plan *model.Plan, global int64, now time.Time) time.Time {
	at := *sub.ExpiredAt
	if next := NextResetAt(sub, plan, global, now); next != nil {
		at = max(*next, now.Unix())
	}
	return time.Unix(at, 0).In(now.Location())
}

// AdvanceSchedule 仅在已购买完整下一周期 [B,C) 时作废 [now,B)，保留 C-B 秒。
func AdvanceSchedule(sub *model.Subscription, plan *model.Plan, global int64, now time.Time) (model.TrafficSchedule, int64, error) {
	var empty model.TrafficSchedule
	method := ResetMethod(plan, global)
	if !active(sub, now) || plan == nil || method == ResetNever || method < 0 || method > ResetYearExpireDay || sub.Banned != 0 {
		return empty, 0, errNoNewPeriod
	}
	sc := schedule(sub, method, now)
	if sc.ResetAt <= now.Unix() || !ValidSchedule(sc, now.Location()) {
		return empty, 0, errScheduleChanged
	}
	end := boundary(method, sc.ResetAnchor, sc.ResetOffset, time.Unix(sc.ResetAt, 0).In(now.Location()))
	if end <= sc.ResetAt || end > *sub.ExpiredAt {
		return empty, 0, errNotEnoughTime
	}
	delta := sc.ResetAt - now.Unix()
	sc.ResetAt = end - delta
	sc.ResetOffset += delta
	return sc, delta, nil
}

// DailyDue 判断原日历订阅是否应在当天零点重置。
func DailyDue(sub *model.Subscription, method int, now time.Time) bool {
	if !active(sub, now) || Personal(sub, method) {
		return false
	}
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	at := schedule(sub, method, start.Add(-time.Second)).ResetAt
	return at == start.Unix() && validReset(method, at, *sub.ExpiredAt)
}

// MovePast 跳过已消费的重置边界，重复执行不会再次清零。
func MovePast(sc *model.TrafficSchedule, now time.Time) {
	if sc.ResetAt <= now.Unix() {
		sc.ResetAt = boundary(sc.ResetMethod, sc.ResetAnchor, sc.ResetOffset, now)
	}
}

func ScheduleValues(sc model.TrafficSchedule) map[string]any {
	return map[string]any{"traffic_reset_anchor_at": sc.ResetAnchor, "traffic_reset_at": sc.ResetAt, "traffic_reset_offset": sc.ResetOffset, "traffic_reset_method": sc.ResetMethod, "traffic_reset_plan_id": sc.ResetPlanID}
}
