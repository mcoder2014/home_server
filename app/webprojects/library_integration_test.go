package webprojects

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/db"
	repository "github.com/mcoder2014/home_server/domain/repository/webprojects"
	service "github.com/mcoder2014/home_server/domain/service/webprojects"
	"github.com/mcoder2014/home_server/utils"
	"github.com/stretchr/testify/require"
)

// Run only against a dedicated, migrated test schema with synthetic rows.
func TestWebLibraryMariaDB(t *testing.T) {
	dsn := os.Getenv("WEB_LIBRARY_TEST_DSN")
	if dsn == "" {
		t.Skip("set WEB_LIBRARY_TEST_DSN for isolated MariaDB")
	}
	require.Contains(t, dsn, "/web_library_test?")
	require.NoError(t, db.InitDatabase(dsn))
	var database string
	require.NoError(t, db.MasterDB().Raw("SELECT DATABASE()").Scan(&database).Error)
	require.Equal(t, "web_library_test", database)
	prev := config.Global()
	defer config.SetGlobalConfig(prev)
	conf := config.WebProjectsConfig{Enabled: true, LibraryMode: "enabled", StorageRoot: t.TempDir(), DeleteRetentionDays: 7, MaxUploadBytes: 1 << 20, MaxFileBytes: 1 << 20, MaxProjectBytes: 1 << 24, MaxReleases: 10}
	config.SetGlobalConfig(config.Config{WebProjects: conf})
	owner := time.Now().UnixNano()
	principal := &utils.Principal{UserID: owner, Kind: "user"}
	repo := repository.New()
	app := New(repo)
	ctx := context.Background()
	create := func(parent int64, name string) repository.Folder {
		f, err := app.ChangeFolder(ctx, principal, repository.FolderChange{Parent: &parent, Name: &name})
		require.NoError(t, err)
		return f
	}
	root := int64(0)
	a := create(root, "Alpha")
	dup := "alpha"
	_, err := app.ChangeFolder(ctx, principal, repository.FolderChange{Parent: &root, Name: &dup})
	require.ErrorIs(t, err, service.ErrConflict)
	b := create(a.ID, "二级")
	_, err = app.ChangeFolder(ctx, principal, repository.FolderChange{ID: a.ID, Revision: 1, Parent: &b.ID})
	require.ErrorIs(t, err, service.ErrUnprocessable)
	leaf := b
	for i := 3; i <= 10; i++ {
		leaf = create(leaf.ID, fmt.Sprint(i))
	}
	_, err = app.ChangeFolder(ctx, principal, repository.FolderChange{Parent: &leaf.ID, Name: &dup})
	require.ErrorIs(t, err, service.ErrUnprocessable)
	other := create(root, "Other")
	_, err = app.ChangeFolder(ctx, principal, repository.FolderChange{ID: a.ID, Revision: 1, Parent: &other.ID})
	require.ErrorIs(t, err, service.ErrUnprocessable)
	list, err := repo.Folders(ctx, owner, root, 1, "")
	require.NoError(t, err)
	require.True(t, list.HasMore)
	require.True(t, list.Items[0].HasChildren)
	list, err = repo.Folders(ctx, owner, root, 1, list.NextCursor)
	require.NoError(t, err)
	require.Equal(t, other.ID, list.Items[0].ID)
	_, err = repo.Folders(ctx, owner+1, a.ID, 10, "")
	require.ErrorIs(t, err, service.ErrNotFound)
	folder := strconv.FormatInt(leaf.ID, 10)
	input := service.CreateProjectInput{FolderID: &folder, Name: "日记", Slug: fmt.Sprintf("diary-%d", owner), ClientRequestID: "first"}
	p, err := app.CreateProject(owner, input, principal)
	require.NoError(t, err)
	id, _ := strconv.ParseInt(p.ID, 10, 64)
	query := func(q, scope string) repository.LibraryPage {
		page, err := repo.Library(ctx, repository.LibraryQuery{Owner: owner, Scope: scope, Query: q, Limit: 20, Counts: true})
		require.NoError(t, err)
		return page
	}
	require.Len(t, query("日", "all").Items[0].FolderPath, 10)
	require.Len(t, query("diary", "all").Items, 1)
	_, err = app.ChangeFolder(ctx, principal, repository.FolderChange{ID: leaf.ID, Revision: 1, Delete: true})
	require.ErrorIs(t, err, service.ErrConflict)
	upload := func(title string) int64 {
		release, err := app.UploadRelease(&conf, owner, id, "page.html", "", "", strings.NewReader("<title>"+title+"</title>"), principal)
		require.NoError(t, err)
		return release.ID
	}
	first := upload("雪山")
	require.Empty(t, query("雪山", "all").Items)
	p, err = app.PublishRelease(&conf, owner, id, first, p.Revision, principal)
	require.NoError(t, err)
	second := upload("海岸")
	require.Equal(t, []string{"title"}, query("雪山", "all").Items[0].MatchFields)
	p, err = app.PublishRelease(&conf, owner, id, second, p.Revision, principal)
	require.NoError(t, err)
	require.Empty(t, query("雪山", "all").Items)
	p, err = app.PublishRelease(&conf, owner, id, first, p.Revision, principal)
	require.NoError(t, err)
	require.Empty(t, query("海岸", "all").Items)
	move, err := repo.MoveProject(ctx, principal, id, p.Revision, root)
	require.NoError(t, err)
	_, err = repo.MoveProject(ctx, principal, id, p.Revision, leaf.ID)
	require.ErrorIs(t, err, service.ErrConflict)
	_, err = app.CreateProject(owner, input, principal)
	require.ErrorIs(t, err, service.ErrConflict)
	require.Equal(t, int64(1), query("", "unfiled").Counts.Unfiled)
	name := "旅行"
	p, err = app.UpdateProject(owner, id, move.Revision, service.UpdateProjectInput{Name: &name}, principal)
	require.NoError(t, err)
	require.Empty(t, query("日记", "all").Items)
	require.Len(t, query("旅行", "all").Items, 1)
	p, err = app.ChangeProjectStatus(owner, id, p.Revision, "delete", 7, principal)
	require.NoError(t, err)
	require.Empty(t, query("雪山", "all").Items)
	require.Len(t, query("雪山", "trash").Items, 1)
	p, err = app.ChangeProjectStatus(owner, id, p.Revision, "restore", 7, principal)
	require.NoError(t, err)
	require.Equal(t, "disabled", p.Status)
	left, right := create(root, "Left"), create(root, "Right")
	done := make(chan error, 2)
	for _, pair := range [][2]int64{{left.ID, right.ID}, {right.ID, left.ID}} {
		go func(source, target int64) {
			_, err := app.ChangeFolder(ctx, principal, repository.FolderChange{ID: source, Revision: 1, Parent: &target})
			done <- err
		}(pair[0], pair[1])
	}
	e1, e2 := <-done, <-done
	require.True(t, e1 == nil && errors.Is(e2, service.ErrUnprocessable) || e2 == nil && errors.Is(e1, service.ErrUnprocessable), "%v %v", e1, e2)
}
