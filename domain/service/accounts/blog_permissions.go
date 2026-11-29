package accounts

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/model"
	apperrors "github.com/mcoder2014/home_server/errors"
	"gorm.io/gorm"
)

var permissionSchemaInstalled atomic.Bool

// Database identity installations can run without the optional blog migration.
// Once the table exists, disabling the blog UI must never lift an account login ban.
func InitLoginPermissions(ctx context.Context) error {
	database, err := database(ctx)
	if err != nil {
		return err
	}
	var count int64
	if err = database.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ? AND table_type = 'BASE TABLE'", dal.UserPermissionTable).Scan(&count).Error; err != nil {
		return err
	}
	if config.Global().Blogs.Enabled && count == 0 {
		return apperrors.WithMessage(apperrors.ErrDependency, "请先安装用户权限迁移")
	}
	permissionSchemaInstalled.Store(count != 0)
	return nil
}

func checkLoginPermission(tx *gorm.DB, user *model.UserAccount) error {
	// An external author never owns credentials, including during a rollback of blog configuration.
	if user.Source == model.AccountSourceBlogExternal {
		return apperrors.ErrForbidden
	}
	if !permissionSchemaInstalled.Load() && !config.Global().Blogs.Enabled {
		return nil
	}
	denied, err := dal.BlogPermissionDenied(tx, user.ID, model.PermissionLogin)
	if err != nil {
		return normalizeError(err)
	}
	if denied {
		return apperrors.ErrForbidden
	}
	return nil
}

func UserPermissionEffects(ctx context.Context, id int64) (map[string]string, error) {
	database, err := database(ctx)
	if err != nil {
		return nil, err
	}
	effects := map[string]string{model.PermissionLogin: "default", model.PermissionBlogPublish: "default"}
	account, err := dal.QueryAccount(database, id, false)
	if err != nil {
		return nil, normalizeError(err)
	}
	if account == nil {
		return nil, apperrors.ErrNotFound
	}
	if !permissionSchemaInstalled.Load() && !config.Global().Blogs.Enabled {
		return effects, nil
	}
	var denied []string
	if err = database.Table(dal.UserPermissionTable).Where("user_id = ? AND effect = ?", id, "deny").Pluck("auth_key", &denied).Error; err != nil {
		return nil, normalizeError(err)
	}
	for _, key := range denied {
		effects[key] = "deny"
	}
	return effects, nil
}

func availableAdmins(tx *gorm.DB) *gorm.DB {
	q := tx.Table(dal.AccountTable).Where("role = ? AND status = ? AND must_change_password = ?", model.RoleAdmin, model.AccountActive, false)
	if permissionSchemaInstalled.Load() || config.Global().Blogs.Enabled {
		q = q.Where("source <> ? AND NOT EXISTS (SELECT 1 FROM user_permission_overrides p WHERE p.user_id = user_account.id AND p.auth_key = ? AND p.effect = ?)", model.AccountSourceBlogExternal, model.PermissionLogin, "deny")
	}
	return q
}

// Called after AdminChange locks the actor, target and admin serialization row.
// Only this path changes an override; the revision, login sessions and audit follow the same commit.
func changeUserPermission(tx *gorm.DB, actorID int64, target *model.UserAccount, key string, input AdminInput) error {
	if !permissionSchemaInstalled.Load() && !config.Global().Blogs.Enabled {
		return apperrors.ErrDependency
	}
	if target.Status == model.AccountDeleted || (key == model.PermissionLogin && target.Source == model.AccountSourceBlogExternal && input.Effect != "deny") {
		return apperrors.ErrConflict
	}
	if input.Effect != "default" && input.Effect != "deny" {
		return apperrors.ErrInvalid
	}
	denied, err := dal.BlogPermissionDenied(tx, target.ID, key)
	if err != nil {
		return err
	}
	// Existing admin actions also use this set when evaluating the last usable administrator.
	if key == model.PermissionLogin && input.Effect == "deny" && !denied && target.Role == model.RoleAdmin {
		var count int64
		if actorID == target.ID {
			return apperrors.WithMessage(apperrors.ErrForbidden, "此操作需由另一名管理员执行")
		}
		if err = availableAdmins(tx).Where("id <> ?", target.ID).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return apperrors.WithMessage(apperrors.ErrForbidden, "必须保留至少一名可用管理员")
		}
	}
	if denied == (input.Effect == "deny") {
		return nil
	}
	now := time.Now()
	if input.Effect == "deny" {
		row := model.UserPermissionOverride{UserID: target.ID, AuthKey: key, Effect: "deny", UpdatedBy: actorID, UpdateTime: now}
		err = tx.Table(dal.UserPermissionTable).Create(&row).Error
	} else {
		err = tx.Table(dal.UserPermissionTable).Where("user_id = ? AND auth_key = ?", target.ID, key).Delete(&model.UserPermissionOverride{}).Error
	}
	if err != nil {
		return err
	}
	fields := map[string]interface{}{"revision": target.Revision + 1, "update_time": now}
	if key == model.PermissionLogin && input.Effect == "deny" {
		target.AuthVersion++
		fields["auth_version"] = target.AuthVersion
		if err = suspendApplicationsTx(tx, target.ID, false); err != nil {
			return err
		}
	}
	updated, err := dal.UpdateAccount(tx, target.ID, target.Revision, fields)
	if err != nil {
		return err
	}
	if !updated {
		return apperrors.ErrConflict
	}
	target.Revision++
	target.UpdateTime = now
	before := "default"
	if denied {
		before = "deny"
	}
	return writeBlogAudit(tx, actorID, "set-permission", "user", target.ID, input.Reason, map[string]string{key: before}, map[string]string{key: input.Effect})
}

func writeBlogAudit(tx *gorm.DB, actor int64, action, kind string, target int64, reason string, before, after interface{}) error {
	oldJSON, err := json.Marshal(before)
	if err != nil {
		return err
	}
	newJSON, err := json.Marshal(after)
	if err != nil {
		return err
	}
	row := model.AdminAuditLog{ActorUserID: actor, Action: action, TargetType: kind, TargetID: target, BeforeSummary: string(oldJSON), AfterSummary: string(newJSON), Reason: reason, Result: "success", CreateTime: time.Now()}
	return tx.Table(dal.AdminAuditTable).Create(&row).Error
}
