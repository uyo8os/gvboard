package migrate

import (
	"context"
	"fmt"
	"strings"

	"gorm.io/gorm"

	"gvboard/internal/config"
	"gvboard/internal/model"
)

// fix 分支的增量 SQL 可单独部署，各表独立判断。先执行可重试的 MySQL DDL，
// 再在同一事务中导入数据，不删除原表。旧版 Gvboard 已补过列的库也可以补迁。
func stepV2BoardFix(ctx context.Context, m *Migrator) error {
	if m.driver != config.DriverMySQL {
		return nil
	}
	db := m.db.WithContext(ctx)
	if err := fixEmailCollation(db, m); err != nil {
		return err
	}
	logCols, err := m.columns(db, "v2_traffic_advance_log")
	if err != nil {
		return err
	}
	legacyLog := logCols["plan_id"] && logCols["plan_name"]
	if legacyLog {
		// 原表这两列 NOT NULL 且无默认值。新日志只写订阅，不再写套餐。
		if err := db.Exec("ALTER TABLE v2_traffic_advance_log ALTER COLUMN plan_id SET DEFAULT 0, ALTER COLUMN plan_name SET DEFAULT ''").Error; err != nil {
			return err
		}
	}

	before := len(m.report.Notices)
	err = db.Transaction(func(tx *gorm.DB) error {
		if legacyLog {
			// 已删除账号保留日志，订阅 ID 用 0 表示无法关联，不把套餐 ID 当订阅 ID。
			r := tx.Exec(`UPDATE v2_traffic_advance_log l
				LEFT JOIN v2_subscription s ON s.user_id=l.user_id AND s.is_primary=1
				SET l.subscription_id=COALESCE(s.id,0), l.subscription_name=l.plan_name
				WHERE l.subscription_id=0 AND COALESCE(l.subscription_name,'')=''`)
			if r.Error != nil {
				return r.Error
			}
			m.report.Notices = append(m.report.Notices, fmt.Sprintf("已转换 %d 条提前开启周期记录，旧套餐列保留", r.RowsAffected))
		}
		cols, err := m.columns(tx, "v2_user")
		if err != nil {
			return err
		}
		if cols["traffic_reset_anchor_at"] && cols["traffic_reset_offset"] && cols["traffic_reset_at"] && cols["traffic_reset_plan_id"] && cols["traffic_reset_method"] {
			// 仅迁移仍对应原套餐的有效个人周期，不覆盖 Gvboard 已建立的周期。
			r := tx.Exec(`UPDATE v2_subscription s JOIN v2_user u ON u.id=s.user_id
				SET s.traffic_reset_anchor_at=u.traffic_reset_anchor_at, s.traffic_reset_offset=u.traffic_reset_offset,
					s.traffic_reset_at=u.traffic_reset_at, s.traffic_reset_plan_id=u.traffic_reset_plan_id,
					s.traffic_reset_method=u.traffic_reset_method
				WHERE s.is_primary=1 AND s.traffic_reset_anchor_at=0 AND s.traffic_reset_at=0
				  AND u.traffic_reset_anchor_at>0 AND u.traffic_reset_at>0 AND u.traffic_reset_offset>=0
				  AND u.traffic_reset_method IN (0,1,3,4) AND u.traffic_reset_plan_id=s.plan_id
				  AND s.expired_at <=> u.expired_at`)
			if r.Error != nil {
				return r.Error
			}
			m.report.Notices = append(m.report.Notices, fmt.Sprintf("已为 %d 条主订阅恢复个人流量重置周期", r.RowsAffected))
		}
		if err := importFixRestrictions(tx, m); err != nil {
			return err
		}
		return importFixSpeed(tx, m)
	})
	if err != nil {
		m.report.Notices = m.report.Notices[:before]
	}
	return err
}

// fix 的邮箱唯一索引区分大小写，而 Gvboard 在 MySQL 上直接通过 email = ? 匹配。
func fixEmailCollation(db *gorm.DB, m *Migrator) error {
	var binary int
	if err := db.Raw(`SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema=DATABASE() AND table_name='v2_user' AND column_name='email'
		  AND column_type='varchar(64)' AND collation_name='utf8mb4_bin' AND is_nullable='NO'`).Scan(&binary).Error; err != nil || binary == 0 {
		return err
	}
	var conflicts []string
	if err := db.Raw(`SELECT GROUP_CONCAT(id ORDER BY id) FROM v2_user
		GROUP BY email COLLATE utf8mb4_unicode_ci HAVING COUNT(*)>1 LIMIT 20`).Scan(&conflicts).Error; err != nil {
		return err
	}
	if len(conflicts) > 0 {
		return fmt.Errorf("邮箱按 Gvboard 排序规则比较时存在冲突，请先修改这些账号的邮箱再迁移，用户 ID 分组为 %s", strings.Join(conflicts, " / "))
	}
	if err := db.Exec("ALTER TABLE v2_user MODIFY COLUMN email varchar(64) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci NOT NULL").Error; err != nil {
		return err
	}
	m.report.Notices = append(m.report.Notices, "已将邮箱索引调整为不区分大小写，保留原邮箱")
	return nil
}

func importFixRestrictions(tx *gorm.DB, m *Migrator) error {
	if ok, err := m.tableExists(tx, "v2_insider_guard_consumption_restrict"); err != nil {
		return err
	} else if ok {
		r := tx.Exec(`UPDATE v2_user u JOIN v2_insider_guard_consumption_restrict r ON r.user_id=u.id
			SET u.consumption_restricted=1 WHERE u.consumption_restricted=0`)
		if r.Error != nil {
			return r.Error
		}
		m.report.Notices = append(m.report.Notices, fmt.Sprintf("已恢复 %d 个账号的消费限制", r.RowsAffected))
	}
	cols, err := m.columns(tx, "v2_insider_guard_restrict")
	if err != nil || len(cols) == 0 {
		return err
	}
	// 早期版本没有 mode，全部为假入口。仅排除指定节点的账号不能扩大为全量假入口。
	where := ""
	if cols["mode"] {
		where = " AND r.mode='decoy'"
		var invalid int
		if err := tx.Raw(`SELECT COUNT(*) FROM v2_insider_guard_restrict WHERE mode NOT IN ('decoy','exclude') OR mode IS NULL`).Scan(&invalid).Error; err != nil {
			return err
		}
		if invalid > 0 {
			return fmt.Errorf("v2_insider_guard_restrict 有 %d 条未知限制类型，请核对 mode", invalid)
		}
	}
	r := tx.Exec(`UPDATE v2_user u JOIN v2_insider_guard_restrict r ON r.user_id=u.id
		SET u.decoy_entry=1 WHERE u.decoy_entry=0` + where)
	if r.Error != nil {
		return r.Error
	}
	m.report.Notices = append(m.report.Notices, fmt.Sprintf("已恢复 %d 个账号的假入口限制，原站风控审计和复核历史保留在原表", r.RowsAffected))
	if !cols["mode"] {
		return nil
	}
	// 部分 5.7 实例没有 JSON_ARRAYAGG。按受限账号读取，避免 GROUP_CONCAT 截断节点列表。
	var users []int64
	if err := tx.Raw(`SELECT r.user_id FROM v2_insider_guard_restrict r JOIN v2_user u ON u.id=r.user_id
		WHERE r.mode='exclude' AND u.subscription_excluded_nodes IS NULL ORDER BY r.user_id`).Scan(&users).Error; err != nil {
		return err
	}
	for _, uid := range users {
		var keys []string
		if err := tx.Raw(`SELECT CONCAT(node_type, ':', node_id) FROM v2_insider_guard_node_exclusion
			WHERE user_id=? ORDER BY node_type,node_id`, uid).Scan(&keys).Error; err != nil {
			return err
		}
		if len(keys) == 0 {
			return fmt.Errorf("用户 ID %d 缺少节点排除明细，请核对 v2_insider_guard_node_exclusion", uid)
		}
		if err := tx.Table("v2_user").Where("id=?", uid).UpdateColumn("subscription_excluded_nodes", model.StrList(keys)).Error; err != nil {
			return err
		}
	}
	m.report.Notices = append(m.report.Notices, fmt.Sprintf("已恢复 %d 个账号的节点排除限制", len(users)))
	return nil
}
