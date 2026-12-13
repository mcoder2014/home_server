package webprojects

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/model"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"gorm.io/gorm"
)

const maxDepth = 10

type FolderRef struct {
	ID   int64  `json:"id,string"`
	Name string `json:"name"`
}

type Folder struct {
	FolderRef   `gorm:"embedded"`
	ParentID    int64  `json:"parent_id,string"`
	Revision    int64  `json:"revision"`
	Depth       int    `json:"depth"`
	HasChildren bool   `json:"has_children"`
	NameKey     string `json:"-"`
}
type FolderPage struct {
	Breadcrumbs []FolderRef `json:"breadcrumbs"`
	Items       []Folder    `json:"items"`
	HasMore     bool        `json:"has_more"`
	NextCursor  string      `json:"next_cursor"`
}

func getFolder(tx *gorm.DB, owner, id int64) (Folder, error) {
	var f Folder
	err := tx.Table("web_project_folder").Select("id,parent_id,name,name_key,revision").Where("owner_user_id=? AND id=?", owner, id).Take(&f).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return f, apperrors.ErrNotFound
	}
	return f, err
}

// Resolve all visible paths at once. Only walk up, never enumerate siblings or their descendants.
func folderPaths(tx *gorm.DB, owner int64, ids []int64) (map[int64][]FolderRef, error) {
	paths := map[int64][]FolderRef{0: {}}
	if len(ids) == 0 {
		return paths, nil
	}
	var rows []struct {
		Leaf, ID, ParentID int64
		Name               string
	}
	err := tx.Raw(`WITH RECURSIVE chain AS (
        SELECT id AS leaf,id,parent_id,name,1 AS depth FROM web_project_folder
        WHERE owner_user_id=? AND id<>0 AND id IN ?
        UNION ALL
        SELECT c.leaf,f.id,f.parent_id,f.name,c.depth+1 FROM chain c
        JOIN web_project_folder f ON f.owner_user_id=? AND f.id=c.parent_id
        WHERE c.parent_id<>0 AND c.depth < ?
    ) SELECT leaf,id,parent_id,name FROM chain ORDER BY leaf,depth DESC`, owner, ids, owner, maxDepth).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if len(paths[row.Leaf]) == 0 && row.ParentID != 0 {
			return nil, apperrors.ErrDependency
		}
		paths[row.Leaf] = append(paths[row.Leaf], FolderRef{row.ID, row.Name})
	}
	for _, id := range ids {
		if paths[id] == nil {
			return nil, apperrors.ErrNotFound
		}
	}
	return paths, nil
}

func (r *Repository) Folders(ctx context.Context, owner, parent int64, limit int, cursor string) (FolderPage, error) {
	page := FolderPage{Items: []Folder{}, Breadcrumbs: []FolderRef{}}
	key, err := decodeKey(cursor, fmt.Sprintf("folders/%d/%d", owner, parent))
	if err != nil || cursor != "" && (key.Name == "" || len(key.Name) > 256 || key.ID != 0) {
		return page, apperrors.ErrInvalid
	}
	err = db.MasterDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if parent != 0 {
			paths, err := folderPaths(tx, owner, []int64{parent})
			if err != nil {
				return err
			}
			page.Breadcrumbs = paths[parent]
		}
		err := tx.Raw(`SELECT f.id,f.parent_id,f.name,f.name_key,f.revision,
            EXISTS(SELECT 1 FROM web_project_folder c FORCE INDEX (uk_wpf_sibling) WHERE c.owner_user_id=f.owner_user_id AND c.parent_id=f.id) AS has_children
            FROM web_project_folder f WHERE f.owner_user_id=? AND f.parent_id=? AND f.name_key>? AND f.id<>0
            ORDER BY f.name_key LIMIT ?`, owner, parent, []byte(key.Name), limit+1).Scan(&page.Items).Error
		if err != nil {
			return err
		}
		if len(page.Items) > limit {
			page.Items = page.Items[:limit]
			key.Name = page.Items[limit-1].NameKey
			page.HasMore = true
			page.NextCursor, err = key.encode()
		}
		for i := range page.Items {
			page.Items[i].Depth = len(page.Breadcrumbs) + 1
		}
		return err
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return page, err
}

// The upsert holds an exclusive lock on this owner's hidden root until commit.
// Every change of parent (including project creation) acquires it before reading the tree.
func lockTree(tx *gorm.DB, owner int64) error {
	return tx.Exec(`INSERT INTO web_project_folder(owner_user_id,id,parent_id,name,name_key)
        VALUES(?,0,0,'','') ON DUPLICATE KEY UPDATE id=0`, owner).Error
}

func treeWrite(ctx context.Context, principal *utils.Principal, run func(*gorm.DB) error) error {
	return db.MasterDB().WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		principals := []*utils.Principal{principal}
		if err := requireWritePolicy(tx, principal.UserID, principals, nil); err != nil {
			return err
		}
		if err := lockTree(tx, principal.UserID); err != nil {
			return err
		}
		if err := run(tx); err != nil {
			return err
		}
		return checkWriteExpiry(principals)
	}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
}

type FolderChange struct {
	ID, Revision int64
	Name         *string
	Parent       *int64
	Delete       bool
}

func (r *Repository) ChangeFolder(ctx context.Context, principal *utils.Principal, change FolderChange) (Folder, error) {
	owner := principal.UserID
	result := Folder{FolderRef: FolderRef{ID: change.ID}, Revision: 1}
	err := treeWrite(ctx, principal, func(tx *gorm.DB) error {
		if change.Revision != 0 {
			current, err := getFolder(tx, owner, change.ID)
			if err != nil {
				return err
			}
			if current.Revision != change.Revision {
				return apperrors.ErrConflict
			}
			if change.Delete {
				return deleteEmpty(tx, owner, change.ID)
			}
			result = current
		}
		moving := change.Parent != nil && result.ParentID != *change.Parent
		if change.Parent != nil {
			result.ParentID = *change.Parent
		}
		if change.Name != nil {
			result.Name = *change.Name
			result.NameKey = Normalize(result.Name)
		}
		paths, err := folderPaths(tx, owner, []int64{result.ParentID})
		if err != nil {
			return err
		}
		for _, node := range paths[result.ParentID] {
			if node.ID == change.ID {
				return apperrors.WithMessage(apperrors.ErrUnprocessable, "不能移入自身或子文件夹")
			}
		}
		result.Depth = len(paths[result.ParentID]) + 1
		height := 1
		if moving && change.Revision != 0 {
			err := tx.Raw(`WITH RECURSIVE subtree AS (
                SELECT id,1 AS height FROM web_project_folder WHERE owner_user_id=? AND id=?
                UNION ALL
                SELECT f.id,s.height+1 FROM subtree s JOIN web_project_folder f FORCE INDEX (uk_wpf_sibling)
                ON f.owner_user_id=? AND f.parent_id=s.id WHERE s.height<?
            ) SELECT MAX(height) FROM subtree`, owner, change.ID, owner, maxDepth).Scan(&height).Error
			if err != nil {
				return err
			}
		}
		if result.Depth+height-1 > maxDepth {
			return apperrors.WithMessage(apperrors.ErrUnprocessable, "文件夹最多 10 层，请选择更上层的位置")
		}
		if change.Revision == 0 {
			return tx.Exec("INSERT INTO web_project_folder(owner_user_id,id,parent_id,name,name_key) VALUES(?,?,?,?,?)", owner, change.ID, result.ParentID, result.Name, []byte(result.NameKey)).Error
		}
		result.Revision++
		if err := tx.Exec("UPDATE web_project_folder SET parent_id=?,name=?,name_key=?,revision=? WHERE owner_user_id=? AND id=?", result.ParentID, result.Name, []byte(result.NameKey), result.Revision, owner, change.ID).Error; err != nil {
			return err
		}
		return tx.Raw("SELECT EXISTS(SELECT 1 FROM web_project_folder WHERE owner_user_id=? AND parent_id=?)", owner, change.ID).Scan(&result.HasChildren).Error
	})
	return result, err
}

func deleteEmpty(tx *gorm.DB, owner, id int64) error {
	var occupied bool
	err := tx.Raw(`SELECT EXISTS(SELECT 1 FROM web_project_folder WHERE owner_user_id=? AND parent_id=?)
        OR EXISTS(SELECT 1 FROM web_project WHERE owner_user_id=? AND folder_id=?)`, owner, id, owner, id).Scan(&occupied).Error
	if err != nil {
		return err
	}
	if occupied {
		return apperrors.WithMessage(apperrors.ErrConflict, "文件夹非空，请检查子文件夹、回收站和待清理的网页")
	}
	return tx.Exec("DELETE FROM web_project_folder WHERE owner_user_id=? AND id=?", owner, id).Error
}

type MoveResult struct {
	ID         int64     `json:"id,string"`
	FolderID   int64     `json:"folder_id,string"`
	Revision   int64     `json:"revision"`
	UpdateTime time.Time `json:"update_time"`
}

func (r *Repository) MoveProject(ctx context.Context, principal *utils.Principal, id, revision, target int64) (MoveResult, error) {
	owner := principal.UserID
	var result MoveResult
	err := treeWrite(ctx, principal, func(tx *gorm.DB) error {
		p, err := dal.LockOwnedWebProject(tx, owner, id)
		if err != nil {
			return err
		}
		if p == nil || p.Status == model.WebProjectStatusDeleted {
			return apperrors.ErrNotFound
		}
		if p.ModerationStatus != "" && p.ModerationStatus != "normal" {
			return apperrors.ErrForbidden
		}
		if p.Revision != revision {
			return apperrors.ErrConflict
		}
		result = MoveResult{p.ID, target, p.Revision, p.UpdateTime}
		if p.FolderID == target {
			return nil
		}
		if target != 0 {
			if _, err := getFolder(tx, owner, target); err != nil {
				return err
			}
		}
		result.Revision++
		result.UpdateTime = time.Now().Truncate(time.Microsecond)
		updated, err := dal.UpdateProjectFields(tx, owner, id, revision, map[string]interface{}{"folder_id": target, "revision": result.Revision, "update_time": result.UpdateTime})
		if err != nil {
			return err
		}
		if !updated {
			return apperrors.ErrConflict
		}
		return nil
	})
	return result, err
}
