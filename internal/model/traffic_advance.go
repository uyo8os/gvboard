package model

// TrafficSchedule 属于单条订阅。保留首次提前前的日历锚点和累计平移秒数。
type TrafficSchedule struct {
	ResetAnchor int64 `gorm:"column:traffic_reset_anchor_at" json:"-"`
	ResetOffset int64 `gorm:"column:traffic_reset_offset" json:"-"`
	ResetAt     int64 `gorm:"column:traffic_reset_at" json:"-"`
	ResetPlanID int64 `gorm:"column:traffic_reset_plan_id" json:"-"`
	ResetMethod int   `gorm:"column:traffic_reset_method" json:"-"`
}

type TrafficAdvanceLog struct {
	ID               int64  `gorm:"column:id;primaryKey" json:"id"`
	UserID           int64  `gorm:"column:user_id" json:"user_id"`
	Email            string `gorm:"column:email" json:"email"`
	SubscriptionID   int64  `gorm:"column:subscription_id" json:"subscription_id"`
	SubscriptionName string `gorm:"column:subscription_name" json:"subscription_name"`
	DeductSeconds    int64  `gorm:"column:deduct_seconds" json:"deduct_seconds"`
	OldExpiredAt     int64  `gorm:"column:old_expired_at" json:"old_expired_at"`
	NewExpiredAt     int64  `gorm:"column:new_expired_at" json:"new_expired_at"`
	CreatedAt        int64  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (TrafficAdvanceLog) TableName() string { return "v2_traffic_advance_log" }
