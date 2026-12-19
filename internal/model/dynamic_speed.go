package model

// DynamicSpeedRule 节点编号按协议独立，节点键使用 type:id。空套餐列表表示不限制套餐。
type DynamicSpeedRule struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Enabled   int     `json:"enabled"`
	Nodes     StrList `json:"nodes"`
	PlanIDs   IntList `json:"plan_ids"`
	Daily     int     `json:"daily"`
	Period    int64   `json:"period"`
	Threshold int64   `json:"threshold"`
	Speed     int64   `json:"speed"`
	Duration  int64   `json:"duration"`
	Kick      int     `json:"kick"`
	Since     int64   `json:"-"`
	CreatedAt int64   `json:"created_at"`
	UpdatedAt int64   `json:"updated_at"`
}

func (DynamicSpeedRule) TableName() string { return "v2_dynamic_speed_rule" }

// DynamicSpeedRecord 每条规则、订阅只有一个最新窗口（slot=1），此前触发过的窗口保留为历史（slot=NULL）。
type DynamicSpeedRecord struct {
	ID             int64  `json:"id"`
	RuleID         int64  `json:"rule_id"`
	SubscriptionID int64  `json:"subscription_id"`
	UserID         int64  `json:"user_id"`
	PlanID         int64  `json:"plan_id"`
	PlanSince      int64  `json:"-"`
	Slot           *int   `json:"-"`
	WindowEnd      int64  `json:"window_end"`
	Used           int64  `json:"used"`
	Details        JSON   `json:"details"`
	Speed          int64  `json:"speed"`
	TriggeredAt    int64  `json:"triggered_at"`
	ReleaseAt      int64  `json:"release_at"`
	Reason         string `json:"reason"`
	CreatedAt      int64  `json:"created_at" gorm:"autoCreateTime:false"`
	UpdatedAt      int64  `json:"updated_at" gorm:"autoUpdateTime:false"`
}

func (DynamicSpeedRecord) TableName() string { return "v2_dynamic_speed_record" }
