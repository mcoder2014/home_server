package webprojects

import (
	"time"

	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/model"
	apperrors "github.com/mcoder2014/home_server/errors"
)

// Scan by the existing owner/id index. Each item below has a separate transaction and checkpoint.
func (r *Repository) LibraryBatch(owner, after int64) ([]model.WebProject, error) {
	var projects []model.WebProject
	err := db.MasterDB().Table("web_project AS p").Select("id,owner_user_id,revision,status,current_release_id").
		Where("(p.owner_user_id > ? OR (p.owner_user_id = ? AND p.id > ?))", owner, owner, after).
		Where("(p.status <> ? OR (?))", model.WebProjectStatusDeleted, retained(time.Now())).
		Order("p.owner_user_id,p.id").Limit(100).Find(&projects).Error
	return projects, err
}

// Backfill operates offline, as the service account. Do not mutate project time, revision or state.
func (r *Repository) Backfill(p model.WebProject, snapshot *model.WebProjectRelease, title model.EntryTitle) error {
	return r.Transaction(func(tx *Transaction) error {
		current, err := dal.LockOwnedWebProject(tx.database, p.OwnerUserID, p.ID)
		if err != nil {
			return err
		}
		if current == nil || current.Status != p.Status || current.Revision != p.Revision {
			return apperrors.ErrConflict
		}
		if p.Status == model.WebProjectStatusDeleted {
			var retainedNow bool
			err := tx.database.Table("web_project AS p").Select("(?) AS kept", retained(time.Now())).Where("p.id=?", p.ID).Scan(&retainedNow).Error
			if err != nil {
				return err
			}
			if !retainedNow {
				return apperrors.ErrConflict
			}
		}
		if snapshot == nil {
			if current.CurrentReleaseID != nil {
				return apperrors.ErrConflict
			}
			return replaceTerms(tx.database, current, "")
		}
		if current.CurrentReleaseID == nil || *current.CurrentReleaseID != snapshot.ID {
			return apperrors.ErrConflict
		}
		locked, err := tx.LockRelease(p.ID, snapshot.ID)
		if err != nil {
			return err
		}
		if locked == nil || locked.UploadedBy != p.OwnerUserID || locked.Status != model.WebProjectReleaseReady {
			return apperrors.ErrConflict
		}
		return tx.IndexRelease(current, locked, snapshot, title)
	})
}
