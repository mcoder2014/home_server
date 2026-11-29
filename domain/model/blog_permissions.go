package model

import "time"

const (
	PermissionLogin           = "account.login"
	PermissionBlogPublish     = "blogs.publish"
	AccountSourceBlogExternal = "blog_external"
)

type UserPermissionOverride struct {
	UserID     int64     `gorm:"column:user_id;primaryKey"`
	AuthKey    string    `gorm:"column:auth_key;primaryKey"`
	Effect     string    `gorm:"column:effect"`
	UpdatedBy  int64     `gorm:"column:updated_by"`
	UpdateTime time.Time `gorm:"column:update_time"`
}

// BlogAuthorBinding stores external IDs as strings, including any leading zeros.
// The account and its owner are permanent; the owner may rotate the authorized application.
type BlogAuthorBinding struct {
	Source         string `json:"source"`
	ExternalUserID string `json:"external_user_id"`
	AuthorUserID   int64  `json:"author_user_id,string"`
	OwnerUserID    int64  `json:"owner_user_id,string"`
	ApplicationID  int64  `json:"application_id,string"`
	Revision       int64  `json:"revision"`
}
