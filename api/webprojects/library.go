package webprojects

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	application "github.com/mcoder2014/home_server/app/webprojects"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/model"
	repository "github.com/mcoder2014/home_server/domain/repository/webprojects"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils/ginfmt"
	"golang.org/x/text/unicode/norm"
)

func requireLibrary(c *gin.Context) {
	if config.Global().WebProjects.LibraryMode != "enabled" {
		ginfmt.Fail(c, apperrors.ErrNotFound)
		c.Abort()
		return
	}
	if p := currentPrincipal(c); p == nil || p.UserID != currentUserID(c) || p.UserID <= 0 {
		ginfmt.Fail(c, apperrors.ErrUnauthorized)
		c.Abort()
		return
	}
	c.Next()
}

func folderID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 0 || strconv.FormatInt(id, 10) != raw {
		return 0, apperrors.ErrInvalid
	}
	return id, nil
}

func searchText(raw string) string {
	q := repository.Normalize(strings.TrimSpace(raw))
	u, err := url.Parse(q)
	if err == nil && (u.Scheme == "" || u.Scheme == "http" || u.Scheme == "https") && strings.HasPrefix(u.Path, "/p/") {
		slug, _, _ := strings.Cut(u.Path[3:], "/")
		if slug != "" {
			return "/p/" + slug
		}
	}
	return q
}

func parseLibrary(values url.Values) (repository.LibraryQuery, error) {
	q := repository.LibraryQuery{Scope: values.Get("scope"), Sort: values.Get("sort"), Cursor: values.Get("cursor")}
	limit, err := optionalLimit(values.Get("limit"))
	raw := values.Get("q")
	if err != nil || limit > 100 || !utf8.ValidString(raw) || utf8.RuneCountInString(raw) > 300 {
		return q, apperrors.ErrInvalid
	}
	q.Limit, q.Query = limit, searchText(raw)
	if q.Scope == "" {
		q.Scope = "all"
	}
	if q.Sort == "" {
		q.Sort = "updated_desc"
	}
	if q.Sort != "updated_desc" && q.Sort != "updated_asc" {
		return q, apperrors.ErrInvalid
	}
	if q.Scope != "folder" && values.Has("folder_id") {
		return q, apperrors.ErrInvalid
	}
	switch q.Scope {
	case "folder":
		q.Folder, err = folderID(values.Get("folder_id"))
		if err != nil || q.Folder == 0 || q.Query != "" {
			return q, apperrors.ErrInvalid
		}
	case "unfiled":
		if q.Query != "" {
			return q, apperrors.ErrInvalid
		}
	case "all", "trash":
	default:
		return q, apperrors.ErrInvalid
	}
	if s := values.Get("status"); s != "" {
		status, ok := model.ParseWebProjectStatus(s)
		if !ok || (status == model.WebProjectStatusDeleted) != (q.Scope == "trash") {
			return q, apperrors.ErrInvalid
		}
		q.Status = status
	}
	switch values.Get("include_counts") {
	case "1":
		q.Counts = q.Cursor == "" && q.Query == ""
	case "", "0":
	default:
		return q, apperrors.ErrInvalid
	}
	return q, nil
}

func listLibrary(c *gin.Context) {
	q, err := parseLibrary(c.Request.URL.Query())
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	q.Owner = currentUserID(c)
	page, err := repository.New().Library(c.Request.Context(), q)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	ginfmt.Success(c, http.StatusOK, page)
}

func listFolders(c *gin.Context) {
	parent, err := folderID(c.DefaultQuery("parent_id", "0"))
	limit, limitErr := optionalLimit(c.Query("limit"))
	if err != nil || limitErr != nil || limit > 100 {
		ginfmt.Fail(c, apperrors.ErrInvalid)
		return
	}
	page, err := repository.New().Folders(c.Request.Context(), currentUserID(c), parent, limit, c.Query("cursor"))
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	ginfmt.Success(c, http.StatusOK, page)
}

func changeFolder(c *gin.Context) {
	var input struct {
		Parent *string `json:"parent_id"`
		Name   *string `json:"name"`
	}
	change := repository.FolderChange{Delete: c.Request.Method == http.MethodDelete}
	if c.Request.Method != http.MethodPost {
		id, rev, err := projectAndRevision(c)
		if err != nil {
			ginfmt.Fail(c, err)
			return
		}
		change.ID, change.Revision = id, rev
	}
	if !change.Delete {
		if c.ShouldBindJSON(&input) != nil || input.Parent == nil && input.Name == nil || change.Revision == 0 && (input.Name == nil || input.Parent == nil) {
			ginfmt.Fail(c, apperrors.ErrInvalid)
			return
		}
		if input.Parent != nil {
			id, err := folderID(*input.Parent)
			if err != nil {
				ginfmt.Fail(c, err)
				return
			}
			change.Parent = &id
		}
		if input.Name != nil {
			name := norm.NFC.String(strings.TrimSpace(*input.Name))
			if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || utf8.RuneCountInString(name) > 64 || utf8.RuneCountInString(repository.Normalize(name)) > 64 {
				ginfmt.Fail(c, apperrors.WithMessage(apperrors.ErrInvalid, "文件夹名称限 1 至 64 个字，不能包含斜杠或使用 . 和 .."))
				return
			}
			change.Name = &name
		}
	}
	folder, err := application.Default.ChangeFolder(c.Request.Context(), currentPrincipal(c), change)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	switch c.Request.Method {
	case http.MethodDelete:
		ginfmt.Success(c, http.StatusOK, gin.H{"id": strconv.FormatInt(change.ID, 10)})
	case http.MethodPost:
		ginfmt.Success(c, http.StatusCreated, folder)
	default:
		ginfmt.Success(c, http.StatusOK, folder)
	}
}

func moveProject(c *gin.Context) {
	id, rev, err := projectAndRevision(c)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	var input struct {
		FolderID string `json:"folder_id"`
	}
	if c.ShouldBindJSON(&input) != nil {
		ginfmt.Fail(c, apperrors.ErrInvalid)
		return
	}
	target, err := folderID(input.FolderID)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	moved, err := repository.New().MoveProject(c.Request.Context(), currentPrincipal(c), id, rev, target)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	ginfmt.Success(c, http.StatusOK, moved)
}
