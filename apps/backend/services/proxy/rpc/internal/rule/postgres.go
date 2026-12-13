package rule

import (
	"context"
	"maps"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func (Rule) TableName() string { return "proxy_rule" }

// Open 启动时加载完整规则表；运行中由同一个 Manager 串行写入和发布。
func Open(db *gorm.DB, targets map[string]string) (*Manager, error) {
	var rows []Rule
	if err := db.Find(&rows).Error; err != nil {
		return nil, err
	}
	return New(slices.Collect(maps.Keys(targets)), rows, func(ctx context.Context, r Rule, remove bool) error {
		tx := db.WithContext(ctx)
		if remove {
			return tx.Where("action = ?", r.Action).Delete(&Rule{}).Error
		}
		updates := clause.AssignmentColumns([]string{"target", "method", "path", "protocol", "enabled", "allow_user", "allow_agent", "description"})
		updates = append(updates, clause.Assignment{Column: clause.Column{Name: "updated_at"}, Value: gorm.Expr("now()")})
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "action"}}, DoUpdates: updates}).Create(&r).Error
	})
}
