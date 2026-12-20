package migrate

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"gvboard/internal/config"
	"gvboard/internal/model"
)

// 在原安装表上补 fix 分支 database/install.sql、update.sql 中涉及数据转换的差异。
func TestMigrateV2BoardFixMySQL(t *testing.T) {
	db := openTestDB(t, config.DriverMySQL)
	loadOriginalSchema(t, db)
	seedOriginalData(t, db)
	exec := func(sql string) {
		t.Helper()
		if err := db.Exec(sql).Error; err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE v2_user MODIFY email varchar(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL,
		ADD auth_version char(32) NOT NULL DEFAULT '',
		ADD traffic_reset_anchor_at bigint, ADD traffic_reset_offset bigint unsigned NOT NULL DEFAULT 0,
		ADD traffic_reset_at bigint, ADD traffic_reset_plan_id int, ADD traffic_reset_method tinyint`)
	exec(`UPDATE v2_user SET traffic_reset_anchor_at=1700000000, traffic_reset_offset=300,
		traffic_reset_at=1800000000, traffic_reset_method=0, traffic_reset_plan_id=1, auth_version='old' WHERE id IN (1,9)`)
	exec(`CREATE TABLE v2_traffic_advance_log (id bigint unsigned AUTO_INCREMENT PRIMARY KEY,
		user_id int NOT NULL, email varchar(64) NOT NULL, plan_id int NOT NULL, plan_name varchar(255) NOT NULL,
		deduct_seconds bigint unsigned NOT NULL, old_expired_at bigint NOT NULL, new_expired_at bigint NOT NULL,
		created_at bigint NOT NULL, KEY email_id(email,id))`)
	exec(`INSERT INTO v2_traffic_advance_log VALUES(37,1,'a@x.com',7,'原套餐',30,500,470,1),(38,404,'x@x.com',8,'已删账号',30,500,470,1)`)
	exec(`CREATE TABLE v2_insider_guard_restrict (user_id int PRIMARY KEY, mode varchar(16) NOT NULL DEFAULT 'decoy')`)
	exec(`CREATE TABLE v2_insider_guard_node_exclusion (user_id int, node_type varchar(40), node_id int, PRIMARY KEY(user_id,node_type,node_id))`)
	exec(`CREATE TABLE v2_insider_guard_consumption_restrict (user_id int PRIMARY KEY)`)
	exec(`INSERT INTO v2_insider_guard_restrict VALUES(1,'exclude'),(5,'decoy')`)
	exec(`INSERT INTO v2_insider_guard_node_exclusion VALUES(1,'vmess',2),(1,'v2node',1),(9,'trojan',2)`)
	exec(`INSERT INTO v2_insider_guard_consumption_restrict VALUES(5)`)
	exec(`CREATE TABLE v2_speed_limit_rule (id int PRIMARY KEY,name varchar(255), daily_enabled tinyint,
		plan_limit_enabled tinyint,plan_ids text,node_ids text,trigger_period int,threshold bigint,speed_limit int,
		limit_duration int,disconnect_existing_connections tinyint,enable tinyint,created_at int,updated_at int)`)
	exec(`INSERT INTO v2_speed_limit_rule VALUES
		(6,'每日',1,1,'["1"]','[{"type":"vmess","id":"2"},{"type":"v2node","id":1}]',7200,99,8,3600,1,1,1,2),
		(7,'滚动',0,0,'[2]','[{"type":"v2node","id":1}]',600,100,5,300,0,1,1,1),
		(8,'范围异常',0,1,'[]','[{"type":"v2node","id":1}]',600,100,5,300,0,1,1,1)`)
	exec(`CREATE TABLE v2_speed_limit_record (id int PRIMARY KEY,rule_id int,user_id int,window_start_at int,window_end_at int,
		u bigint,d bigint,node_traffic text,triggered tinyint,triggered_at int,release_at int,released_at int,release_type varchar(10),updated_at int)`)
	exec(`INSERT INTO v2_speed_limit_record VALUES
		(4,6,1,1,100,50,60,'[]',1,20,80,60,'manual',60),
		(5,6,1,UNIX_TIMESTAMP()-30,UNIX_TIMESTAMP()+800,70,50,'{"vmess-2":{"type":"vmess","id":2,"name":"n","rate":2,"u":35,"d":25}}',1,UNIX_TIMESTAMP()-10,UNIX_TIMESTAMP()+900,NULL,NULL,1),
		(6,7,1,UNIX_TIMESTAMP()-20,UNIX_TIMESTAMP()+580,10,20,NULL,0,NULL,NULL,NULL,NULL,1),
		(7,7,9,1,100,1,2,NULL,0,NULL,NULL,NULL,NULL,1)`)

	rep := runMigrate(t, db, config.DriverMySQL)
	if !strings.Contains(strings.Join(rep.Notices, " "), "ID 8") {
		t.Fatalf("异常套餐范围需提示，不能变成全部套餐: %v", rep.Notices)
	}
	var primary, stale model.Subscription
	if err := db.First(&primary, 1).Error; err != nil || primary.TrafficSchedule != (model.TrafficSchedule{ResetAnchor: 1700000000, ResetOffset: 300, ResetAt: 1800000000, ResetPlanID: 1}) {
		t.Fatal("主订阅的重置状态丢失", primary.TrafficSchedule, err)
	}
	if err := db.First(&stale, 9).Error; err != nil || stale.ResetAnchor != 0 {
		t.Fatal("不能套用原套餐的重置状态", err)
	}
	var users []model.User
	if err := db.Order("id").Find(&users).Error; err != nil || len(users) != 3 ||
		users[0].DecoyEntry != 0 || len(users[0].ExcludedNodes) != 2 || !slices.Contains(users[0].ExcludedNodes, "v2node:1") ||
		users[1].DecoyEntry != 1 || users[1].SpendRestricted != 1 || users[2].ExcludedNodes != nil {
		t.Fatal("账号限制转换异常", err)
	}
	var count int64
	if err := db.Table("v2_user").Where("email='A@X.COM' AND auth_version='old'").Count(&count).Error; err != nil || count != 1 {
		t.Fatal("邮箱查询应不区分大小写，保留 auth_version", err)
	}
	var logs []model.TrafficAdvanceLog
	if err := db.Order("id").Find(&logs).Error; err != nil || len(logs) != 2 || logs[0].ID != 37 || logs[0].SubscriptionID != 1 || logs[0].SubscriptionName != "原套餐" || logs[1].SubscriptionID != 0 {
		t.Fatal("周期记录转换异常", logs, err)
	}
	if err := db.Create(&model.TrafficAdvanceLog{UserID: 1, SubscriptionID: 1, Email: "a@x.com", SubscriptionName: "主订阅"}).Error; err != nil {
		t.Fatal("旧表仍有必填字段导致新日志写入失败", err)
	}
	if slices.Contains(rep.CreatedIndexes, "v2_traffic_advance_log.idx_advance_email_id") {
		t.Fatal("不应重复创建已有的 (email,id) 索引")
	}
	var rules []model.DynamicSpeedRule
	if err := db.Order("id").Find(&rules).Error; err != nil || len(rules) != 2 || rules[0].ID != 6 || rules[0].Daily != 1 || rules[0].Kick != 1 ||
		!slices.Equal(rules[0].Nodes, model.StrList{"v2node:1", "vmess:2"}) || !slices.Equal(rules[0].PlanIDs, model.IntList{1}) ||
		len(rules[1].PlanIDs) != 0 || rules[1].Period != 600 || rules[1].Duration != 300 {
		t.Fatal("动态限速规则转换异常", rules, err)
	}
	var records []model.DynamicSpeedRecord
	if err := db.Order("id").Find(&records).Error; err != nil || len(records) != 3 || records[0].Slot != nil || records[0].Reason != "manual" ||
		records[1].Slot == nil || records[1].ReleaseAt != records[1].WindowEnd || records[1].SubscriptionID != 1 || records[1].Used != 120 ||
		!strings.Contains(string(records[1].Details), "vmess:2") || records[2].Slot == nil || records[2].TriggeredAt != 0 || records[2].Used != 30 {
		t.Fatal("动态限速窗口转换异常", records, err)
	}

	exec("UPDATE v2_user SET consumption_restricted=0 WHERE id=5")
	exec("UPDATE v2_subscription SET traffic_reset_offset=400 WHERE id=1")
	exec("DELETE FROM v2_dynamic_speed_rule WHERE id=6")
	rep = runMigrate(t, db, config.DriverMySQL)
	if len(rep.AppliedSteps)+len(rep.CreatedIndexes)+len(rep.AddedColumns) != 0 {
		t.Fatalf("再次迁移应无变化: %+v", rep)
	}
	if err := db.Raw(`SELECT COUNT(*) FROM v2_user u JOIN v2_subscription s ON s.id=1
		WHERE u.id=5 AND u.consumption_restricted=0 AND s.traffic_reset_offset=400 AND NOT EXISTS(SELECT 1 FROM v2_dynamic_speed_rule WHERE id=6)`).Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("重跑不应覆盖迁移后的修改", err)
	}
}

func TestFixSettingsConfirmationMySQL(t *testing.T) {
	db := openTestDB(t, config.DriverMySQL)
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TABLE v2_settings (id int PRIMARY KEY, `type` int)",
		"INSERT INTO v2_settings VALUES(1,42)",
		"CREATE TABLE v2_settings_xboard_bak (id int PRIMARY KEY)",
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	m := New(db, config.DriverMySQL)
	allow := false
	m.ConfirmSettingsBackup = func(name string) bool {
		if name != "v2_settings_xboard_bak_2" {
			t.Fatalf("备份重名: %s", name)
		}
		return allow
	}
	if _, err := m.Run(ctx); !errors.Is(err, ErrForeignSettings) {
		t.Fatal("拒绝时应中止", err)
	}
	if ok, err := m.tableExists(db, migrationTable); err != nil || ok {
		t.Fatal("拒绝时不应改库", err)
	}
	allow = true
	if _, err := m.Run(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.Raw("SELECT `type` FROM v2_settings_xboard_bak_2 WHERE id=1").Scan(&n).Error; err != nil || n != 42 {
		t.Fatal("原表未完整保留", err)
	}
	if err := db.Raw("SELECT COUNT(*) FROM v2_settings").Scan(&n).Error; err != nil || n != 0 {
		t.Fatal("新设置表应为空", err)
	}
}

func TestFixEmailConflictMySQL(t *testing.T) {
	db := openTestDB(t, config.DriverMySQL)
	loadOriginalSchema(t, db)
	seedOriginalData(t, db)
	if err := db.Exec("ALTER TABLE v2_user MODIFY email varchar(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("UPDATE v2_user SET email='A@x.com' WHERE id=5").Error; err != nil {
		t.Fatal(err)
	}
	_, err := New(db, config.DriverMySQL).Run(context.Background())
	if err == nil || !strings.Contains(err.Error(), "1,5") || strings.Contains(err.Error(), "@") {
		t.Fatalf("邮箱冲突应报告 ID，不能合并账号: %v", err)
	}
	if err := db.Exec("UPDATE v2_user SET email='b@x.com' WHERE id=5").Error; err != nil {
		t.Fatal(err)
	}
	runMigrate(t, db, config.DriverMySQL)
}
