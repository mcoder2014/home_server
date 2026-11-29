package accounts_test

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"testing"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/dal/migrations"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/model"
	accountservice "github.com/mcoder2014/home_server/domain/service/accounts"
	appservice "github.com/mcoder2014/home_server/domain/service/applications"
	apperrors "github.com/mcoder2014/home_server/errors"
)

// Adjust the fixture's static settings while retaining the database runtime configuration.
func applyBlogFixtureConfig(t *testing.T, f *httpFixture) {
	t.Helper()
	snapshot := config.Runtime()
	config.SetGlobalConfig(f.conf)
	if err := config.StoreRuntimeSnapshot(snapshot); err != nil {
		t.Fatal(err)
	}
}

func newBlogAuthFixture(t *testing.T) *httpFixture {
	t.Helper()
	f := newHTTPFixture(t)
	ddl, err := migrations.SQL.ReadFile("20261129_user_permissions.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.database.Exec(string(ddl)); err != nil {
		t.Fatal(err)
	}
	f.conf.Blogs.Enabled = true
	applyBlogFixtureConfig(t, f)
	if err = accountservice.InitLoginPermissions(context.Background()); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestHTTPBlogBindingKeepsSourceIdentityAndOwner(t *testing.T) {
	f := newBlogAuthFixture(t)
	admin := f.login(f.owner, integrationPassword)
	member := f.login(f.member, integrationPassword)
	newApp := func(s *browserSession) string {
		data := requireSuccess(t, f.request("POST", "/api/applications", s, map[string]interface{}{"name": "blog fixture", "scopes": []string{"blogs:import"}}, nil))
		return object(data["application"])["id"].(string)
	}
	first, second, foreign := newApp(member), newApp(member), newApp(admin)
	path := "/api/admin/blog-authors/qieman/007"
	input := map[string]interface{}{"application_id": first, "display_name": f.member, "current_password": integrationPassword, "reason": "归档来源"}
	requireDenied(t, f.request("PUT", path, member, input, map[string]string{"If-None-Match": "*"}))
	requireDenied(t, f.request("PUT", path, admin, input, map[string]string{"If-None-Match": "*", "X-CSRF-Token": ""}))
	created := requireSuccess(t, f.request("PUT", path, admin, input, map[string]string{"If-None-Match": "*"}))
	author := created["author_user_id"].(string)
	if author == member.ID || created["owner_user_id"] != member.ID || created["external_user_id"] != "007" || number(created["revision"]) != 1 {
		t.Fatalf("incorrect binding: %#v", created)
	}
	bound := requireSuccess(t, f.request("GET", path, admin, nil, nil))
	if bound["author_user_id"] != author {
		t.Fatal("binding changed between reads")
	}
	effects := requireSuccess(t, f.request("GET", "/api/admin/users/"+author+"/permissions", admin, nil, nil))
	if effects[model.PermissionLogin] != "deny" {
		t.Fatal("author can log in")
	}
	var aliases int
	if err := f.database.QueryRow("SELECT COUNT(*) FROM user_login_alias WHERE user_id=?", author).Scan(&aliases); err != nil || aliases != 0 {
		t.Fatalf("unexpected external login alias: %d %v", aliases, err)
	}
	if _, err := accountservice.CheckApplicationOwner(context.Background(), number(author), []string{"blogs:import"}); !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("external application owner: %v", err)
	}
	requireDenied(t, f.adminAction(admin, author, "login-permission", "PUT", map[string]interface{}{"effect": "default"}))
	if response := f.adminAction(admin, author, "login-permission", "PUT", map[string]interface{}{"effect": "allow"}); response.Status != 400 {
		t.Fatalf("invalid permission effect returned %d", response.Status)
	}
	if response := f.adminAction(admin, author, "delete", "POST", map[string]interface{}{}); response.Status != 403 {
		t.Fatalf("deleting a bound author returned %d", response.Status)
	}
	requireDenied(t, f.adminAction(admin, author, "reset-password", "POST", map[string]interface{}{"generate_password": true}))
	requireDenied(t, f.request("PUT", path, admin, input, map[string]string{"If-None-Match": "*"}))
	input["application_id"] = foreign
	requireDenied(t, f.request("PUT", path, admin, input, map[string]string{"If-Match": "1"}))
	input["application_id"] = second
	delete(input, "display_name")
	rotated := requireSuccess(t, f.request("PUT", path, admin, input, map[string]string{"If-Match": "1"}))
	if rotated["author_user_id"] != author || number(rotated["revision"]) != 2 {
		t.Fatalf("rotation replaced author: %#v", rotated)
	}
	tx := db.MasterDB().Begin()
	defer tx.Rollback()
	_, err := dal.BlogImportAuthor(tx, "qieman", "007", number(member.ID), number(first))
	if !errors.Is(err, apperrors.ErrForbidden) {
		t.Fatalf("previous app still authorized: %v", err)
	}
	got, err := dal.BlogImportAuthor(tx, "qieman", "007", number(member.ID), number(second))
	if err != nil || got.ID != number(author) {
		t.Fatalf("rotated binding for %s: %v", author, err)
	}
	var events int
	if err = f.database.QueryRow("SELECT COUNT(*) FROM admin_audit_log WHERE action='bind-blog-author' AND target_id=?", author).Scan(&events); err != nil || events != 2 {
		t.Fatalf("binding audit: %d %v", events, err)
	}
	requireSuccess(t, f.adminAction(admin, member.ID, "ban", "POST", map[string]interface{}{}))
	if response := f.request("PUT", path, admin, input, map[string]string{"If-Match": "2"}); response.Status != 403 {
		t.Fatalf("binding to an unavailable owner returned %d", response.Status)
	}
	requireSuccess(t, f.request("GET", "/api/auth/me", admin, nil, nil))
}

func TestHTTPLoginAndPublishingDecisionsAreIndependent(t *testing.T) {
	f := newBlogAuthFixture(t)
	admin := f.login(f.owner, integrationPassword)
	member := f.login(f.member, integrationPassword)
	requireSuccess(t, f.adminAction(admin, member.ID, "webdav-permission", "PUT", map[string]interface{}{"permission": "read"}))
	basic := map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(f.member+":"+integrationPassword))}
	if response := f.request("GET", "/webdav/fixture.txt", nil, nil, basic); response.Status != 200 {
		t.Fatal("unable to warm DAV credentials")
	}
	access := f.applicationToken(member, []string{"blogs:import"})
	scope := func(action, effect string) apiResponse {
		return f.adminAction(admin, member.ID, action, "PUT", map[string]interface{}{"effect": effect})
	}
	requireSuccess(t, scope("blog-publish-permission", "deny"))
	effects := requireSuccess(t, f.request("GET", "/api/admin/users/"+member.ID+"/permissions", admin, nil, nil))
	if effects[model.PermissionBlogPublish] != "deny" || effects[model.PermissionLogin] != "default" {
		t.Fatalf("unexpected effects: %#v", effects)
	}
	requireSuccess(t, f.request("GET", "/api/auth/me", member, nil, nil))
	ctx := context.Background()
	p, err := appservice.AuthenticateToken(ctx, access)
	if err != nil || p == nil {
		t.Fatalf("isolated blog publishing ban blocked other authentication: %v", err)
	}
	version := p.AuthVersion
	requireSuccess(t, scope("login-permission", "deny"))
	requireDenied(t, f.request("GET", "/api/auth/me", member, nil, nil))
	requireDenied(t, f.request("POST", "/api/auth/login", nil, map[string]string{"user_name": f.member, "password": integrationPassword}, nil))
	requireDenied(t, f.request("GET", "/webdav/fixture.txt", nil, nil, basic))
	if _, e := appservice.AuthenticateToken(ctx, access); !errors.Is(e, apperrors.ErrUnauthorized) {
		t.Fatalf("app token after login denial: %v", e)
	}
	id, e := strconv.ParseInt(member.ID, 10, 64)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = accountservice.IssueVerifiedSession(ctx, id, version); e == nil {
		t.Fatal("obsolete credential state issued a session")
	}
	var currentVersion int64
	if e = f.database.QueryRow("SELECT auth_version FROM user_account WHERE id=?", id).Scan(&currentVersion); e != nil {
		t.Fatal(e)
	}
	if _, e = accountservice.IssueVerifiedSession(ctx, id, currentVersion); !errors.Is(e, apperrors.ErrForbidden) {
		t.Fatalf("denied account with a current version issued a session: %v", e)
	}
	f.conf.Blogs.Enabled = false
	applyBlogFixtureConfig(t, f)
	if e = accountservice.InitLoginPermissions(ctx); e != nil {
		t.Fatal(e)
	}
	requireDenied(t, f.request("GET", "/webdav_dev/fixture.txt", nil, nil, basic))
	requireSuccess(t, scope("login-permission", "default"))
	f.login(f.member, integrationPassword)
	requireDenied(t, f.request("GET", "/api/auth/me", member, nil, nil))
}
