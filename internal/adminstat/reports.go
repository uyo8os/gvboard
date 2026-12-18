package adminstat

import (
	"context"
	"time"

	"gorm.io/gorm"

	"gvboard/internal/model"
)

// TrafficLeader 同一用户所有订阅按节点倍率折算后的总流量。
type TrafficLeader struct {
	Email string
	Bytes float64
}

// TrafficLeaders 先汇总全部日记录，再取前十。旧版 UserRanks 先截取 30 行，可能漏掉多订阅用户。
func TrafficLeaders(ctx context.Context, db *gorm.DB, day string, now time.Time) ([]TrafficLeader, error) {
	from, to, err := rankRange(day, now)
	if err != nil {
		return nil, err
	}
	db = db.WithContext(ctx)
	top := db.Model(&model.StatUser{}).
		Select("user_id, SUM((u + d) * server_rate) AS total_bytes").
		Where("record_type = ? AND record_at >= ? AND record_at < ?", "d", from, to).
		Group("user_id").Having("SUM((u + d) * server_rate) > 0").
		Order("total_bytes DESC, user_id ASC").Limit(10)
	var rows []TrafficLeader
	err = db.Table("(?) AS t", top).
		Select("COALESCE(u.email, '') AS email, t.total_bytes AS bytes").
		Joins("LEFT JOIN v2_user AS u ON u.id = t.user_id").
		Order("t.total_bytes DESC, t.user_id ASC").Scan(&rows).Error
	return rows, err
}

// IncomeReport 收入与注册统计，金额单位为分。
type IncomeReport struct {
	Today, Yesterday, ThisMonth, NewUsers, LastMonth int64
	DayRegistrations, MonthRegistrations             int64
}

// GetIncomeReport 与管理概况一致，按订单创建时间统计，排除待支付和已取消的订单。
// 从本月一日回退一个月，避免 29～31 日回退时溢出到本月。
func GetIncomeReport(ctx context.Context, db *gorm.DB, now time.Time) (*IncomeReport, error) {
	today := dayStart(now)
	yesterday := today.AddDate(0, 0, -1).Unix()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	last := month.AddDate(0, -1, 0).Unix()
	day, start, end := today.Unix(), month.Unix(), now.Unix()
	db = db.WithContext(ctx)
	var r IncomeReport
	err := db.Table("v2_order AS o").
		Select(`COALESCE(SUM(CASE WHEN o.created_at >= ? THEN o.total_amount END), 0) AS today,
            COALESCE(SUM(CASE WHEN o.created_at >= ? AND o.created_at < ? THEN o.total_amount END), 0) AS yesterday,
            COALESCE(SUM(CASE WHEN o.created_at >= ? THEN o.total_amount END), 0) AS this_month,
            COALESCE(SUM(CASE WHEN o.created_at >= ? AND u.id IS NOT NULL THEN o.total_amount END), 0) AS new_users,
            COALESCE(SUM(CASE WHEN o.created_at < ? THEN o.total_amount END), 0) AS last_month`,
			day, yesterday, day, start, start, start).
		Joins("LEFT JOIN v2_user AS u ON u.id = o.user_id AND u.created_at >= ? AND u.created_at < ?", start, end).
		Where("o.created_at >= ? AND o.created_at < ? AND o.status NOT IN (0, 2)", last, end).
		Scan(&r).Error
	if err != nil {
		return nil, err
	}
	err = db.Model(&model.User{}).
		Select("COUNT(CASE WHEN created_at >= ? THEN 1 END) AS day_registrations, COUNT(*) AS month_registrations", day).
		Where("created_at >= ? AND created_at < ?", start, end).Row().Scan(&r.DayRegistrations, &r.MonthRegistrations)
	return &r, err
}
