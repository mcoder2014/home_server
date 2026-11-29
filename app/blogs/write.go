package blogs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/model"
	"github.com/mcoder2014/home_server/domain/service/accounts"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const postColumns = "id, owner_user_id, author_user_id, title, body_json, visibility, published_at, source_url, source_updated_at, content_hash"

func lockWriter(ctx context.Context, tx *gorm.DB, p *utils.Principal, publish bool) error {
	if p.Kind == "application" {
		enabled, err := accounts.EnabledTx(tx, "auth", "applications_enabled", true)
		if err != nil {
			return err
		}
		if !enabled {
			return apperrors.ErrForbidden
		}
		if _, err = accounts.RequireUserTx(tx, p.UserID, p.AuthVersion, false); err != nil {
			return err
		}
		if err = accounts.RequireApplicationSnapshotTx(tx, p, "blogs:import"); err != nil {
			return err
		}
	} else {
		user, err := accounts.RequireUserSessionTx(tx, utils.GetTokenFromCtx(ctx), p.UserID)
		if err != nil {
			return err
		}
		if user.AuthVersion != p.AuthVersion {
			return apperrors.ErrUnauthorized
		}
	}
	if publish {
		denied, err := dal.BlogPermissionDenied(tx, p.UserID, "blogs.publish")
		if err != nil {
			return err
		}
		if denied {
			return apperrors.WithMessage(apperrors.ErrForbidden, "该账号已被禁止发博客")
		}
	}
	return nil
}

// syncAuthor runs only after the source/owner/application binding has been checked.
// Preserve the avatar version on replays, so existing avatar URLs stay valid.
func syncAuthor(tx *gorm.DB, user *model.UserAccount, name string, avatar []byte) error {
	id := user.ID
	changes := map[string]interface{}{}
	if user.DisplayName != name {
		changes["display_name"] = name
	}
	if len(avatar) > 0 {
		var current model.UserAvatar
		if user.AvatarVersion != 0 {
			err := tx.Table(dal.AccountAvatarTable).Select("content_blob").Where("user_id = ? AND version = ?", id, user.AvatarVersion).Take(&current).Error
			if err != nil {
				return err
			}
		}
		if !bytes.Equal(current.ContentBlob, avatar) {
			version := user.Revision + 1
			entry := model.UserAvatar{UserID: id, Version: version, ContentType: "image/jpeg", ContentBlob: avatar, ByteSize: uint32(len(avatar)), UpdateTime: time.Now()}
			err := tx.Table(dal.AccountAvatarTable).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}}, DoUpdates: clause.AssignmentColumns([]string{"version", "content_type", "content_blob", "byte_size", "update_time"})}).Create(&entry).Error
			if err != nil {
				return err
			}
			changes["avatar_version"] = version
		}
	}
	if len(changes) == 0 {
		return nil
	}
	changes["revision"] = user.Revision + 1
	changes["update_time"] = time.Now()
	ok, err := dal.UpdateAccount(tx, id, user.Revision, changes)
	if err == nil && !ok {
		return apperrors.ErrConflict
	}
	return err
}

// Under the owner's lock, resolve an original request or source revision before
// counting a new article. Revisions keep their ID and visibility. Replaced image
// keys are returned to Write for removal only after the transaction commits.
func upsert(tx *gorm.DB, p *utils.Principal, key *SourceKey, prepared *Prepared) (Receipt, []string, error) {
	in := prepared.Input
	var author *model.UserAccount
	next := Post{OwnerUserID: p.UserID, AuthorUserID: p.UserID, Title: in.Title, Visibility: in.Visibility, SourceURL: in.SourceURL, ContentHash: prepared.Hash}
	find := tx.Table(table).Select(postColumns)
	if key == nil {
		next.ClientRequestID = &in.ClientRequestID
		find = find.Where("owner_user_id = ? AND client_request_id = ?", p.UserID, in.ClientRequestID)
	} else {
		var err error
		author, err = dal.BlogImportAuthor(tx, key.Source, key.User, p.UserID, p.ApplicationID)
		if err != nil {
			return Receipt{}, nil, err
		}
		next.AuthorUserID = author.ID
		next.Source = &key.Source
		next.ExternalUserID = &key.User
		next.SourcePostID = &key.Post
		version := in.SourceUpdatedAt.UnixMicro()
		next.SourceUpdatedAt = &version
		next.PublishedAt = in.PublishedAt.UnixMicro()
		find = find.Where("author_user_id = ? AND source = ? AND source_post_id = ?", author.ID, key.Source, key.Post)
	}
	var old Post
	err := find.Take(&old).Error
	exists := err == nil
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return Receipt{}, nil, err
	}
	if exists {
		if old.OwnerUserID != p.UserID {
			return Receipt{}, nil, apperrors.ErrForbidden
		}
		if key != nil && *next.SourceUpdatedAt < *old.SourceUpdatedAt {
			return Receipt{ID: old.ID, Status: "unchanged", SourceNewer: true}, nil, nil
		}
		sameVersion := key == nil || *next.SourceUpdatedAt == *old.SourceUpdatedAt
		if sameVersion && old.ContentHash != next.ContentHash {
			return Receipt{}, nil, apperrors.ErrConflict
		}
	}
	if author != nil {
		if err = syncAuthor(tx.Session(&gorm.Session{Logger: logger.Discard}), author, in.Author.DisplayName, prepared.Avatar); err != nil {
			return Receipt{}, nil, err
		}
	}
	if exists && (key == nil || *next.SourceUpdatedAt == *old.SourceUpdatedAt) {
		return Receipt{ID: old.ID, Status: "unchanged"}, nil, nil
	}
	encoded, err := json.Marshal(prepared.Blocks)
	if err != nil {
		return Receipt{}, nil, err
	}
	next.BodyJSON = string(encoded)
	// Keep private text, source links and storage keys out of SQL error/slow-query logs.
	articles := tx.Session(&gorm.Session{Logger: logger.Discard}).Table(table)
	if exists {
		var previous []Block
		if err = json.Unmarshal([]byte(old.BodyJSON), &previous); err != nil {
			return Receipt{}, nil, err
		}
		var removed []string
		for _, part := range previous {
			if part.StorageKey != "" {
				removed = append(removed, part.StorageKey)
			}
		}
		err = articles.Where("id = ?", old.ID).Updates(map[string]interface{}{"title": next.Title, "body_json": next.BodyJSON, "published_at": next.PublishedAt, "source_updated_at": *next.SourceUpdatedAt, "source_url": next.SourceURL, "content_hash": next.ContentHash}).Error
		return Receipt{ID: old.ID, Status: "updated"}, removed, err
	}
	var count int64
	if err = tx.Table(table).Where("owner_user_id = ?", p.UserID).Count(&count).Error; err != nil {
		return Receipt{}, nil, err
	}
	if count >= OwnerLimit {
		return Receipt{}, nil, apperrors.WithMessage(apperrors.ErrRateLimited, "该账号已达 100 万篇文章上限")
	}
	next.ID = utils.GenInt64ID()
	if key == nil {
		next.PublishedAt = time.Now().UTC().UnixMicro()
	}
	err = articles.Create(&next).Error
	return Receipt{ID: next.ID, Status: "created"}, nil, err
}

// Write takes the same owner lock for originals and imports. Staged files belong
// to one request only. On an ambiguous COMMIT keep them for offline reconciliation.
func Write(ctx context.Context, p *utils.Principal, key *SourceKey, prepared *Prepared) (Receipt, error) {
	var receipt Receipt
	var previous []string
	committing := false
	err := db.MasterDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWriter(ctx, tx, p, true); err != nil {
			return err
		}
		var e error
		receipt, previous, e = upsert(tx, p, key, prepared)
		if e != nil {
			return e
		}
		if !p.TokenExpiresAt.After(time.Now()) {
			return apperrors.ErrUnauthorized
		}
		committing = true
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if committing && err != nil {
		return receipt, err
	}
	if err != nil || receipt.Status == "unchanged" {
		removeMedia(ctx, prepared.Keys)
	} else if receipt.Status == "updated" {
		removeMedia(ctx, previous)
	}
	return receipt, err
}

func SetVisibility(ctx context.Context, p *utils.Principal, id int64, visibility string) error {
	return db.MasterDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWriter(ctx, tx, p, visibility != "owner"); err != nil {
			return err
		}
		var current Post
		err := tx.Table(table).Select("id, visibility").Where("id = ? AND owner_user_id = ?", id, p.UserID).Take(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return apperrors.ErrNotFound
		}
		if err != nil || current.Visibility == visibility {
			return err
		}
		return tx.Table(table).Where("id = ? AND owner_user_id = ?", id, p.UserID).Update("visibility", visibility).Error
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}
