package webprojects

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/model"
	apperrors "github.com/mcoder2014/home_server/errors"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const scanBudget = 200

type pageKey struct {
	Filter string
	At     time.Time `json:",omitempty"`
	ID     int64     `json:",omitempty"`
	Name   string    `json:",omitempty"`
}

func decodeKey(raw, filter string) (pageKey, error) {
	hash := fmt.Sprintf("v1-%x", sha256.Sum256([]byte(filter)))
	if raw == "" {
		return pageKey{Filter: hash}, nil
	}
	var key pageKey
	if len(raw) > 2048 {
		return key, apperrors.ErrInvalid
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(data, &key) != nil || key.Filter != hash {
		return key, apperrors.ErrInvalid
	}
	return key, nil
}

func (k pageKey) encode() (string, error) {
	data, err := json.Marshal(k)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(data), nil
}

type LibraryQuery struct {
	Owner, Folder              int64
	Scope, Query, Sort, Cursor string
	Status                     model.WebProjectStatus
	Counts                     bool
	Limit                      int
}

type LibraryItem struct {
	ID               int64       `json:"id,string"`
	Name             string      `json:"name"`
	Slug             string      `json:"slug"`
	URL              string      `json:"url"`
	EntryTitle       string      `json:"entry_title"`
	MatchFields      []string    `json:"match_fields"`
	FolderID         int64       `json:"folder_id,string"`
	FolderPath       []FolderRef `json:"folder_path"`
	Status           string      `json:"status"`
	AccessMode       string      `json:"access_mode"`
	ModerationStatus string      `json:"moderation_status"`
	ModerationReason string      `json:"moderation_reason"`
	ContainerMode    string      `json:"container_mode"`
	CurrentReleaseID string      `json:"current_release_id"`
	Revision         int64       `json:"revision"`
	UpdateTime       time.Time   `json:"update_time"`
}

type LibraryCounts struct {
	All     int64 `json:"all" gorm:"column:active_count"`
	Unfiled int64 `json:"unfiled"`
	Trash   int64 `json:"trash"`
}
type LibraryPage struct {
	Items        []LibraryItem  `json:"items"`
	HasMore      bool           `json:"has_more"`
	NextCursor   string         `json:"next_cursor"`
	Continuation string         `json:"continuation"`
	Counts       *LibraryCounts `json:"counts,omitempty"`
}
type libraryRow struct {
	model.WebProject `gorm:"embedded"`
	ReleaseExtra     *string
}

// Match the restore deadline including legacy tombstones without a per-row purge_after.
func retained(now time.Time) clause.Expr {
	conf := config.Global()
	days := conf.WebProjects.DeleteRetentionDays
	if days <= 0 {
		days = 7
	}
	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	if conf.IdentitySource == "database" {
		return gorm.Expr("p.deleted_at IS NOT NULL AND (p.purge_after > ? OR (p.purge_after IS NULL AND p.deleted_at >= ?))", now, cutoff)
	}
	return gorm.Expr("p.deleted_at >= ?", cutoff)
}

func (r *Repository) Library(ctx context.Context, q LibraryQuery) (LibraryPage, error) {
	page := LibraryPage{Items: []LibraryItem{}, Continuation: "end"}
	key, err := decodeKey(q.Cursor, fmt.Sprintf("pages/%d/%d/%s/%d/%s/%s", q.Owner, q.Folder, q.Scope, int(q.Status), q.Sort, q.Query))
	if err != nil || q.Cursor != "" && (key.ID <= 0 || key.At.IsZero() || key.Name != "") {
		return page, apperrors.ErrInvalid
	}
	now := time.Now()
	err = db.MasterDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if q.Scope == "folder" {
			if _, err := getFolder(tx, q.Owner, q.Folder); err != nil {
				return err
			}
		}
		if q.Counts {
			page.Counts = &LibraryCounts{}
			err := tx.Table("web_project AS p").Where("p.owner_user_id = ?", q.Owner).
				Select("COUNT(CASE WHEN p.status <> ? THEN 1 END) AS active_count, COUNT(CASE WHEN p.status <> ? AND p.folder_id = 0 THEN 1 END) AS unfiled, COUNT(CASE WHEN p.status = ? AND (?) THEN 1 END) AS trash", model.WebProjectStatusDeleted, model.WebProjectStatusDeleted, model.WebProjectStatusDeleted, retained(now)).Scan(page.Counts).Error
			if err != nil {
				return err
			}
		}
		rows, err := libraryRows(tx, q, key, now)
		if err != nil {
			return err
		}
		if err := page.collect(rows, q, key); err != nil {
			return err
		}
		ids := make([]int64, 0, len(page.Items))
		for _, it := range page.Items {
			if it.FolderID != 0 {
				ids = append(ids, it.FolderID)
			}
		}
		paths, err := folderPaths(tx, q.Owner, ids)
		if err != nil {
			return err
		}
		for i, item := range page.Items {
			if item.FolderID != 0 {
				page.Items[i].FolderPath = paths[item.FolderID]
			}
		}
		return nil
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return page, err
}

func libraryRows(tx *gorm.DB, q LibraryQuery, key pageKey, now time.Time) ([]libraryRow, error) {
	columns := "p.id,p.name,p.slug,p.folder_id,p.status,p.access_mode,p.container_mode,p.current_release_id,p.update_time,p.revision,r.extra AS release_extra"
	if config.Global().IdentitySource == "database" {
		columns += ",p.moderation_status,p.moderation_reason"
	}
	query := tx.Table("web_project AS p").Select(columns).Where("p.owner_user_id = ?", q.Owner).
		Joins("LEFT JOIN web_project_release AS r ON r.id=p.current_release_id AND r.project_id=p.id AND r.uploaded_by=p.owner_user_id")
	limit := q.Limit + 1
	if q.Query != "" {
		query = query.Joins("JOIN web_project_gram AS g ON g.owner_user_id=p.owner_user_id AND g.project_id=p.id AND g.gram=?", []byte(searchToken(q.Query)))
		limit = scanBudget + 1
	}
	if q.Scope == "folder" || q.Scope == "unfiled" {
		query = query.Where("p.folder_id = ?", q.Folder)
	}
	switch {
	case q.Scope == "trash":
		query = query.Where("p.status = ?", model.WebProjectStatusDeleted).Where(retained(now))
	case q.Status != 0:
		query = query.Where("p.status = ?", q.Status)
	default:
		query = query.Where("p.status <> ?", model.WebProjectStatusDeleted)
	}
	cmp, order := "<", "p.update_time DESC, p.id DESC"
	if q.Sort == "updated_asc" {
		cmp, order = ">", "p.update_time ASC, p.id ASC"
	}
	if key.ID != 0 {
		query = query.Where("(p.update_time "+cmp+" ? OR (p.update_time = ? AND p.id "+cmp+" ?))", key.At, key.At, key.ID)
	}
	var rows []libraryRow
	err := query.Order(order).Limit(limit).Find(&rows).Error
	return rows, err
}

// An extra match must stay on the next page. A scan cursor can skip only examined non-matches.
func (page *LibraryPage) collect(rows []libraryRow, q LibraryQuery, key pageKey) error {
	for i, row := range rows {
		if i == scanBudget {
			page.Continuation = "scan"
			key.At, key.ID = rows[i-1].UpdateTime, rows[i-1].ID
			break
		}
		it := LibraryItem{ID: row.ID, Name: row.Name, Slug: row.Slug, URL: "/p/" + row.Slug + "/", Status: row.Status.String(), AccessMode: row.AccessMode.String(), ContainerMode: row.ContainerMode, FolderID: row.FolderID, FolderPath: []FolderRef{}, Revision: row.Revision, UpdateTime: row.UpdateTime, ModerationStatus: row.ModerationStatus, ModerationReason: row.ModerationReason}
		if it.ModerationStatus == "" {
			it.ModerationStatus = "normal"
		}
		if row.CurrentReleaseID != nil {
			if row.ReleaseExtra == nil {
				return apperrors.ErrDependency
			}
			release := model.WebProjectRelease{Extra: *row.ReleaseExtra}
			title, err := release.EntryTitle()
			if err != nil || title.Version != 1 {
				return apperrors.ErrDependency
			}
			it.EntryTitle = title.Text
			it.CurrentReleaseID = strconv.FormatInt(*row.CurrentReleaseID, 10)
		}
		it.MatchFields = matchFields(q.Query, row.Name, it.EntryTitle, row.Slug)
		if q.Query != "" && len(it.MatchFields) == 0 {
			continue
		}
		if len(page.Items) == q.Limit {
			last := page.Items[q.Limit-1]
			key.At, key.ID = last.UpdateTime, last.ID
			page.Continuation = "matches"
			break
		}
		page.Items = append(page.Items, it)
	}
	if page.Continuation == "end" {
		return nil
	}
	page.HasMore = true
	var err error
	page.NextCursor, err = key.encode()
	return err
}
