package webprojects

import (
	"errors"
	"sort"
	"strings"

	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/model"
	apperrors "github.com/mcoder2014/home_server/errors"
	"golang.org/x/text/unicode/norm"
	"gorm.io/gorm"
)

func Normalize(value string) string {
	return norm.NFC.String(strings.ToLower(norm.NFC.String(value)))
}

// A token is one rune or two adjacent runes in one field, never across two fields.
func projectTerms(name, slug, title string) map[string]bool {
	terms := map[string]bool{}
	for _, field := range []string{name, title, "/p/" + slug + "/"} {
		runes := []rune(Normalize(field))
		for i, r := range runes {
			terms[string(r)] = true
			if i > 0 {
				terms[string(runes[i-1:i+1])] = true
			}
		}
	}
	return terms
}

func searchToken(q string) string {
	runes := []rune(q)
	if strings.HasPrefix(q, "/p/") && len(runes) > 3 {
		runes = runes[3:]
	}
	if len(runes) > 2 {
		runes = runes[:2]
	}
	return string(runes)
}

func matchFields(q, name, title, slug string) []string {
	fields := []string{}
	if q == "" {
		return fields
	}
	if strings.Contains(Normalize(name), q) {
		fields = append(fields, "name")
	}
	if strings.Contains(Normalize(title), q) {
		fields = append(fields, "title")
	}
	if strings.Contains(Normalize("/p/"+slug+"/"), q) {
		fields = append(fields, "url")
	}
	return fields
}

// Project row is locked or newly inserted. Update only changed terms under the same transaction.
func replaceTerms(tx *gorm.DB, p *model.WebProject, title string) error {
	next := projectTerms(p.Name, p.Slug, title)
	var stored []string
	if err := tx.Table("web_project_gram").Where("owner_user_id = ? AND project_id = ?", p.OwnerUserID, p.ID).Pluck("gram", &stored).Error; err != nil {
		return err
	}
	var remove []string
	for _, key := range stored {
		if !next[key] {
			remove = append(remove, key)
		}
		delete(next, key)
	}
	if len(remove) > 0 {
		if err := tx.Exec("DELETE FROM web_project_gram WHERE owner_user_id = ? AND project_id = ? AND gram IN ?", p.OwnerUserID, p.ID, remove).Error; err != nil {
			return err
		}
	}
	if len(next) == 0 {
		return nil
	}
	keys := make([]string, 0, len(next))
	for k := range next {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	type term struct {
		OwnerUserID, ProjectID int64
		Gram                   []byte
	}
	rows := make([]term, len(keys))
	for i, k := range keys {
		rows[i] = term{p.OwnerUserID, p.ID, []byte(k)}
	}
	return tx.Table("web_project_gram").Create(&rows).Error
}

func reindexRenamed(tx *gorm.DB, p *model.WebProject, fields map[string]interface{}) error {
	name, slug := p.Name, p.Slug
	if value, ok := fields["name"].(string); ok {
		name = value
	}
	if value, ok := fields["slug"].(string); ok {
		slug = value
	}
	if p.Name == name && p.Slug == slug {
		return nil
	}
	p.Name, p.Slug = name, slug
	if p.CurrentReleaseID == nil {
		return replaceTerms(tx, p, "")
	}
	r, err := dal.LockWebProjectRelease(tx, p.ID, *p.CurrentReleaseID)
	if err != nil {
		return err
	}
	if r == nil || r.UploadedBy != p.OwnerUserID {
		return errors.New("invalid current release")
	}
	title, err := r.EntryTitle()
	if err != nil {
		return err
	}
	return replaceTerms(tx, p, title.Text)
}

// File reads happen before BEGIN. Revalidate the release identity before using its title.
func (tx *Transaction) IndexRelease(p *model.WebProject, locked, snapshot *model.WebProjectRelease, title model.EntryTitle) error {
	if locked.ID != snapshot.ID || locked.SHA256 != snapshot.SHA256 || locked.EntryFile != snapshot.EntryFile || locked.StorageKey != snapshot.StorageKey || locked.Extra != snapshot.Extra {
		return apperrors.ErrConflict
	}
	current, err := locked.EntryTitle()
	if err != nil {
		return err
	}
	if current.Version != 1 {
		if err := locked.SetEntryTitle(title); err != nil {
			return err
		}
		if err := tx.database.Exec("UPDATE web_project_release SET extra = ?, update_time = update_time WHERE project_id = ? AND id = ?", locked.Extra, p.ID, locked.ID).Error; err != nil {
			return err
		}
		tx.invalidatedReleases = append(tx.invalidatedReleases, [2]int64{p.ID, locked.ID})
	}
	return replaceTerms(tx.database, p, title.Text)
}
