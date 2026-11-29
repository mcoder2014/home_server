package accounts

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/model"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"gorm.io/gorm"
)

var blogSourceName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)

type BlogBindingInput struct {
	DisplayName     string `json:"display_name"`
	ApplicationID   int64  `json:"application_id,string"`
	CurrentPassword string `json:"current_password"`
	Reason          string `json:"reason"`
}

func ValidBlogSource(source, externalID string) bool {
	if !blogSourceName.MatchString(source) || len(externalID) == 0 || len(externalID) > 128 || !utf8.ValidString(externalID) || externalID == "." || externalID == ".." {
		return false
	}
	return !strings.ContainsAny(externalID, "/\\") && strings.IndexFunc(externalID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func GetBlogBinding(ctx context.Context, source, externalID string) (*model.BlogAuthorBinding, error) {
	if !ValidBlogSource(source, externalID) {
		return nil, apperrors.ErrInvalid
	}
	database, err := database(ctx)
	if err != nil {
		return nil, err
	}
	binding, err := dal.ReadBlogBinding(database, source, externalID)
	if err != nil {
		return nil, normalizeError(err)
	}
	if binding == nil {
		return nil, apperrors.ErrNotFound
	}
	return binding, nil
}

// PutBlogBinding runs under the admin serialization row and the current app owner's
// account lock. Creation installs the external identity, binding and audit together.
// A revision may rotate the app within its owner while preserving the author ID.
func PutBlogBinding(ctx context.Context, actorID, actorVersion, revision int64, source, externalID string, input BlogBindingInput) (*model.BlogAuthorBinding, error) {
	input.Reason = strings.TrimSpace(input.Reason)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	if !ValidBlogSource(source, externalID) || input.ApplicationID <= 0 || revision < 0 || input.Reason == "" || len(input.Reason) > 512 || (revision == 0 && input.DisplayName == "") || validateProfile(input.DisplayName, "", "") != nil {
		return nil, apperrors.ErrInvalid
	}
	if !config.Global().Blogs.Enabled {
		return nil, apperrors.ErrForbidden
	}
	verified, err := VerifyAdminPassword(ctx, actorID, input.CurrentPassword)
	if err != nil {
		return nil, err
	}
	database, err := database(ctx)
	if err != nil {
		return nil, err
	}
	client, err := dal.QueryApplicationByID(database, input.ApplicationID)
	if err != nil {
		return nil, normalizeError(err)
	}
	if client == nil {
		return nil, apperrors.ErrNotFound
	}
	var result *model.BlogAuthorBinding
	err = database.Transaction(func(tx *gorm.DB) error {
		if _, e := dal.ReadSiteRuntimeState(tx, true); e != nil {
			return e
		}
		enabled, e := EnabledTx(tx, "auth", "applications_enabled", true)
		if e != nil {
			return e
		}
		if !enabled {
			return apperrors.ErrForbidden
		}
		actor, e := RequireUserTx(tx, actorID, actorVersion, true)
		if e != nil {
			return e
		}
		if actor.PasswordHash != verified.PasswordHash {
			return apperrors.ErrUnauthorized
		}
		if e = LockApplicationOwnerTx(tx, client.OwnerUserID, nil, false); e != nil {
			// The administrator is authenticated. This failure belongs to the target app owner.
			if errors.Is(e, apperrors.ErrUnauthorized) {
				return apperrors.WithMessage(apperrors.ErrForbidden, "采集应用的所有者当前不可用")
			}
			return e
		}
		app, e := dal.LockApplicationByID(tx, input.ApplicationID)
		if e != nil {
			return e
		}
		if app == nil || app.OwnerUserID != client.OwnerUserID || app.Status != model.ApplicationStatusEnabled || !app.ExpiresAt.After(time.Now()) {
			return apperrors.ErrForbidden
		}
		principal := utils.Principal{Scopes: app.Scopes}
		if !principal.Allows("blogs:import") {
			return apperrors.ErrForbidden
		}
		old, e := dal.ReadBlogBinding(tx, source, externalID)
		if e != nil {
			return e
		}
		now := time.Now()
		b := model.BlogAuthorBinding{Source: source, ExternalUserID: externalID, OwnerUserID: client.OwnerUserID, ApplicationID: input.ApplicationID, Revision: revision + 1}
		if old == nil {
			if revision != 0 {
				return apperrors.ErrConflict
			}
			b.AuthorUserID, e = createBlogAuthor(tx, actorID, input.DisplayName, now)
			if e != nil {
				return e
			}
		} else {
			if revision != old.Revision || old.OwnerUserID != client.OwnerUserID {
				return apperrors.ErrConflict
			}
			if old.ApplicationID == input.ApplicationID {
				result = old
				return nil
			}
			b.AuthorUserID = old.AuthorUserID
		}
		if e = saveBlogBinding(tx, &b, actorID, now); e != nil {
			return e
		}
		if e = writeBlogAudit(tx, actorID, "bind-blog-author", "blog_author", b.AuthorUserID, input.Reason, old, &b); e != nil {
			return e
		}
		result = &b
		return nil
	})
	return result, normalizeError(err)
}

func createBlogAuthor(tx *gorm.DB, actorID int64, name string, now time.Time) (int64, error) {
	// Do not register a login alias or issue a password. Identity display uses the normal active user row.
	username := "ext_" + strconv.FormatInt(utils.GenInt64ID(), 36)
	user := model.UserAccount{Username: username, UsernameKey: username, DisplayName: name, PasswordHash: "!", Status: model.AccountActive, Role: model.RoleUser, WebDAVPermission: model.WebDAVNone, Source: model.AccountSourceBlogExternal, AuthVersion: 1, Revision: 1, InviteEligibleAt: now, CreatedByUserID: &actorID, CreateTime: now, UpdateTime: now}
	if err := tx.Table(dal.AccountTable).Create(&user).Error; err != nil {
		return 0, err
	}
	deny := model.UserPermissionOverride{UserID: user.ID, AuthKey: model.PermissionLogin, Effect: "deny", UpdatedBy: actorID, UpdateTime: now}
	if err := tx.Table(dal.UserPermissionTable).Create(&deny).Error; err != nil {
		return 0, err
	}
	return user.ID, nil
}

func saveBlogBinding(tx *gorm.DB, b *model.BlogAuthorBinding, actorID int64, now time.Time) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(raw)
	row := model.SiteConfigCurrent{Namespace: dal.BlogBindingNamespace(b.Source, b.ExternalUserID), Revision: b.Revision, SchemaVersion: 1, ValuesJSON: string(raw), ValuesSHA256: digest[:], UpdatedBy: actorID, UpdateTime: now}
	if row.Revision == 1 {
		return tx.Table(dal.SiteConfigCurrentTable).Create(&row).Error
	}
	changed := tx.Table(dal.SiteConfigCurrentTable).Where("namespace = ? AND revision = ?", row.Namespace, row.Revision-1).Select("revision", "values_json", "values_sha256", "updated_by", "update_time").Updates(&row)
	if changed.Error != nil {
		return changed.Error
	}
	if changed.RowsAffected != 1 {
		return apperrors.ErrConflict
	}
	return nil
}
