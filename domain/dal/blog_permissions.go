package dal

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"

	"github.com/mcoder2014/home_server/domain/model"
	apperrors "github.com/mcoder2014/home_server/errors"
	"gorm.io/gorm"
)

const UserPermissionTable = "user_permission_overrides"

func BlogPermissionDenied(tx *gorm.DB, userID int64, key string) (bool, error) {
	var count int64
	err := tx.Table(UserPermissionTable).Where("user_id = ? AND auth_key = ? AND effect = ?", userID, key, "deny").Count(&count).Error
	return count != 0, err
}

// The prefix is outside the runtime configuration registry. The full identity
// is stored and checked as well as the collision-resistant, 64-byte-safe key.
func BlogBindingNamespace(source, externalID string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + externalID))
	return "blog-author-" + base64.RawURLEncoding.EncodeToString(sum[:])
}

func ReadBlogBinding(tx *gorm.DB, source, externalID string) (*model.BlogAuthorBinding, error) {
	rows, err := ReadSiteConfigs(tx, []string{BlogBindingNamespace(source, externalID)}, false)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	row := rows[0]
	digest := sha256.Sum256([]byte(row.ValuesJSON))
	var b model.BlogAuthorBinding
	if row.SchemaVersion != 1 || !bytes.Equal(digest[:], row.ValuesSHA256) || json.Unmarshal([]byte(row.ValuesJSON), &b) != nil || b.Source != source || b.ExternalUserID != externalID || b.Revision != row.Revision || b.Revision < 1 || b.AuthorUserID <= 0 || b.OwnerUserID <= 0 || b.ApplicationID <= 0 || b.OwnerUserID == b.AuthorUserID {
		return nil, apperrors.ErrDependency
	}
	return &b, nil
}

// Called in the publishing transaction after its owner and application locks.
// Binding updates take that same owner's lock and never move ownership.
func BlogImportAuthor(tx *gorm.DB, source, externalID string, ownerID, appID int64) (*model.UserAccount, error) {
	b, err := ReadBlogBinding(tx, source, externalID)
	if err != nil {
		return nil, err
	}
	if b == nil || b.OwnerUserID != ownerID || b.ApplicationID != appID {
		return nil, apperrors.ErrForbidden
	}
	author, err := QueryAccount(tx, b.AuthorUserID, true)
	if err != nil {
		return nil, err
	}
	if author == nil || author.Source != model.AccountSourceBlogExternal || author.Status != model.AccountActive || author.MustChangePassword {
		return nil, apperrors.ErrForbidden
	}
	denied, err := BlogPermissionDenied(tx, b.AuthorUserID, model.PermissionLogin)
	if err != nil {
		return nil, err
	}
	if !denied {
		return nil, apperrors.ErrForbidden
	}
	return author, nil
}
