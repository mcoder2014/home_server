package blogs

import (
	"time"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/model"
)

const (
	table           = "blog_posts"
	MaxPhotoBytes   = 8 << 20
	MaxPayloadBytes = 1 << 20
	MaxRequestBytes = 64 << 20
	OwnerLimit      = 1_000_000
)

// Block is the persisted ordered content. Storage keys are never included in API responses.
type Block struct {
	Type        string `json:"type"`
	Text        string `json:"text,omitempty"`
	Label       string `json:"label,omitempty"`
	ImageID     string `json:"image_id,omitempty"`
	StorageKey  string `json:"storage_key,omitempty"`
	ContentType string `json:"content_type,omitempty"`
	Digest      string `json:"digest,omitempty"`
}

type Post struct {
	ID              int64
	OwnerUserID     int64
	AuthorUserID    int64
	Title           string
	BodyJSON        string `gorm:"column:body_json"`
	Visibility      string
	PublishedAt     int64
	ClientRequestID *string
	Source          *string
	ExternalUserID  *string
	SourcePostID    *string
	SourceURL       string `gorm:"column:source_url"`
	SourceUpdatedAt *int64
	ContentHash     string
}

type InputBlock struct {
	Type    string `json:"type"`
	Text    string `json:"text,omitempty"`
	FileRef string `json:"file_ref,omitempty"`
	Label   string `json:"label,omitempty"`
}
type AuthorInput struct {
	DisplayName string `json:"display_name"`
	AvatarFile  string `json:"avatar_file"`
}
type Input struct {
	Title           string       `json:"title"`
	Body            []InputBlock `json:"body"`
	Visibility      string       `json:"visibility"`
	ClientRequestID string       `json:"client_request_id"`
	Author          *AuthorInput `json:"author"`
	SourceURL       string       `json:"source_url"`
	PublishedAt     *time.Time   `json:"published_at"`
	SourceUpdatedAt *time.Time   `json:"source_updated_at"`
}
type SourceKey struct{ Source, User, Post string }
type Receipt struct {
	ID          int64  `json:"id,string"`
	Status      string `json:"status"`
	SourceNewer bool   `json:"source_newer,omitempty"`
}
type PublicBlock struct {
	Type    string `json:"type"`
	Text    string `json:"text,omitempty"`
	Label   string `json:"label,omitempty"`
	ImageID string `json:"image_id,omitempty"`
	URL     string `json:"url,omitempty"`
}
type View struct {
	ID          int64             `json:"id,string"`
	Title       string            `json:"title"`
	Body        []PublicBlock     `json:"body"`
	Visibility  string            `json:"visibility"`
	IsOwner     bool              `json:"is_owner"`
	Author      model.UserDisplay `json:"author"`
	SourceURL   string            `json:"source_url,omitempty"`
	PublishedAt time.Time         `json:"published_at"`
}
type Page struct {
	Items      []View `json:"items"`
	NextCursor string `json:"next_cursor"`
	CanPublish bool   `json:"can_publish"`
}

// The same bounded, private, fsync-and-rename storage used by file sharing,
// with a separate root and no file-sharing records or public file URLs.
func Storage() config.FileSharingConfig {
	c := config.Global().Blogs
	return config.FileSharingConfig{Enabled: c.Enabled, StorageRoot: c.StorageRoot, MaxFileBytes: MaxPhotoBytes}
}
