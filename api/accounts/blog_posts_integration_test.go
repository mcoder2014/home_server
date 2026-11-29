package accounts_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	blogapi "github.com/mcoder2014/home_server/api/blogs"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/data"
	"github.com/mcoder2014/home_server/domain/dal/migrations"
	"github.com/mcoder2014/home_server/domain/service/fileshare"
	"github.com/stretchr/testify/require"
)

func newBlogPostsFixture(t *testing.T) *httpFixture {
	t.Helper()
	f := newBlogAuthFixture(t)
	ddl, err := migrations.SQL.ReadFile("20261129_blog_posts.sql")
	require.NoError(t, err)
	_, err = f.database.Exec(string(ddl))
	require.NoError(t, err)
	f.conf.Blogs.StorageRoot = filepath.Join(t.TempDir(), "blogs")
	conf := config.FileSharingConfig{Enabled: true, StorageRoot: f.conf.Blogs.StorageRoot}
	require.NoError(t, fileshare.Init(&conf, f.conf.WebDAV.SharePath, f.conf.WebProjects.StorageRoot))
	applyBlogFixtureConfig(t, f)
	require.NoError(t, blogapi.InitRouter())
	data.ForRange(func(method, path string, handlers ...gin.HandlerFunc) {
		if strings.HasPrefix(path, "/api/blogs/") {
			f.router.Handle(method, path, handlers...)
		}
	})
	return f
}

// Create and bind a real application and exchange its secret through the normal token route.
func blogImporter(t *testing.T, f *httpFixture, admin, owner *browserSession) (map[string]string, string) {
	t.Helper()
	app := requireSuccess(t, f.request("POST", "/api/applications", owner, map[string]interface{}{"name": "archive importer", "scopes": []string{"blogs:import"}}, nil))
	identity := object(app["application"])
	bound := requireSuccess(t, f.request("PUT", "/api/admin/blog-authors/example/001", admin, map[string]interface{}{"application_id": identity["id"], "display_name": "来源作者", "current_password": integrationPassword, "reason": "合成导入测试"}, map[string]string{"If-None-Match": "*"}))
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {identity["access_key"].(string)}, "client_secret": {app["secret_key"].(string)}}
	token := f.request("POST", "/api/auth/token", nil, form.Encode(), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	require.Equal(t, 200, token.Status)
	var issued struct {
		AccessToken string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(token.Raw, &issued))
	require.NotEmpty(t, issued.AccessToken)
	return map[string]string{"Authorization": "Bearer " + issued.AccessToken}, bound["author_user_id"].(string)
}

func blogFixtureImage(t *testing.T, shade uint8) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 2, 2))
	im.Set(0, 0, color.RGBA{R: shade, A: 255})
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, im))
	return buf.Bytes()
}

// Files travel as genuine multipart fields, just as they do from the Vue editor and the collector.
func blogForm(t *testing.T, payload interface{}, files map[string][]byte) ([]byte, string) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	raw, err := json.Marshal(payload)
	require.NoError(t, err)
	require.NoError(t, w.WriteField("payload", string(raw)))
	for name, image := range files {
		part, err := w.CreateFormFile(name, name+".png")
		require.NoError(t, err)
		_, err = part.Write(image)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return body.Bytes(), w.FormDataContentType()
}

func TestHTTPBlogOriginalPrivacyPagination(t *testing.T) {
	f := newBlogPostsFixture(t)
	owner := f.login(f.owner, integrationPassword)
	member := f.login(f.member, integrationPassword)
	path := "/api/blogs/posts"
	content := map[string]interface{}{"client_request_id": "original-1", "title": "读书随笔", "visibility": "owner", "body": []map[string]string{
		{"type": "paragraph", "text": "我的**重点**"}, {"type": "quote", "text": "一段引用"}, {"type": "image", "file_ref": "img2", "label": "第二张"}, {"type": "image", "file_ref": "img1", "label": "第一张"},
	}}
	first, second := blogFixtureImage(t, 12), blogFixtureImage(t, 98)
	raw, ct := blogForm(t, content, map[string][]byte{"img1": first, "img2": second})
	headers := map[string]string{"Content-Type": ct}
	requireDenied(t, f.request("POST", path, nil, raw, headers))
	requireDenied(t, f.request("POST", path, owner, raw, map[string]string{"Content-Type": ct, "X-CSRF-Token": ""}))
	receipt := requireSuccess(t, f.request("POST", path, owner, raw, headers))
	require.Equal(t, "created", receipt["status"])
	id := receipt["id"].(string)
	require.Equal(t, map[string]interface{}{"id": id, "status": "unchanged"}, requireSuccess(t, f.request("POST", path, owner, raw, headers)))
	dirs, err := os.ReadDir(filepath.Join(f.conf.Blogs.StorageRoot, owner.ID))
	require.NoError(t, err)
	require.Len(t, dirs, 2, "a replay must release its private image directories")
	original := requireSuccess(t, f.request("GET", path+"/"+id, owner, nil, nil))
	parts := original["body"].([]interface{})
	require.Equal(t, "一段引用", object(parts[1])["text"])
	require.Equal(t, "第二张", object(parts[2])["label"])
	imgURL := object(parts[2])["url"].(string)
	require.Equal(t, second, f.request("GET", imgURL, owner, nil, nil).Raw)
	require.Equal(t, "image/png", f.request("HEAD", imgURL, owner, nil, nil).Header.Get("Content-Type"))
	require.Equal(t, 404, f.request("GET", imgURL, member, nil, nil).Status)
	requireDenied(t, f.request("GET", imgURL, nil, nil, nil))
	require.Equal(t, 404, f.request("GET", path+"/"+id, member, nil, nil).Status)
	require.Empty(t, requireSuccess(t, f.request("GET", path, member, nil, nil))["items"])
	requireSuccess(t, f.request("PATCH", path+"/"+id, owner, map[string]string{"visibility": "authenticated"}, nil))
	require.Equal(t, second, f.request("GET", imgURL, member, nil, nil).Raw)
	requireDenied(t, f.request("PATCH", path+"/"+id, member, map[string]string{"visibility": "owner"}, nil))
	content["title"] = "同请求号换内容"
	raw, ct = blogForm(t, content, map[string][]byte{"img1": first, "img2": second})
	require.Equal(t, 409, f.request("POST", path, owner, raw, map[string]string{"Content-Type": ct}).Status)
	requireSuccess(t, f.request("POST", path, owner, map[string]interface{}{"client_request_id": "original-2", "body": []map[string]string{{"type": "paragraph", "text": "另一篇"}}}, nil))
	page := requireSuccess(t, f.request("GET", path+"?limit=1", member, nil, nil))
	require.Len(t, page["items"], 1)
	require.Equal(t, true, page["can_publish"])
	tail := requireSuccess(t, f.request("GET", path+"?limit=1&cursor="+url.QueryEscape(page["next_cursor"].(string)), member, nil, nil))
	require.Equal(t, id, object(tail["items"].([]interface{})[0])["id"])
	require.Equal(t, "", tail["next_cursor"])
}

func TestHTTPBlogImportRevisionsAndBan(t *testing.T) {
	f := newBlogPostsFixture(t)
	admin := f.login(f.owner, integrationPassword)
	owner := f.login(f.member, integrationPassword)
	auth, authorID := blogImporter(t, f, admin, owner)
	path := "/api/blogs/imports/example/001/posts/note-1"
	published := "2024-12-03T10:30:00+08:00"
	payload := map[string]interface{}{"title": "来源原帖", "source_url": "https://example.org/original/1", "author": map[string]string{"display_name": "外部作者", "avatar_file": "avatar"}, "published_at": published, "source_updated_at": published, "body": []map[string]string{{"type": "image", "file_ref": "pic"}}}
	pic := blogFixtureImage(t, 167)
	send := func(files map[string][]byte) apiResponse {
		raw, ct := blogForm(t, payload, files)
		return f.request("PUT", path, nil, raw, map[string]string{"Content-Type": ct, "Authorization": auth["Authorization"]})
	}
	files := map[string][]byte{"pic": pic, "avatar": pic}
	require.Equal(t, 422, send(map[string][]byte{"pic": pic}).Status)
	require.Equal(t, 422, send(map[string][]byte{"pic": pic[:26], "avatar": pic}).Status)
	requireDenied(t, f.request("PUT", path, owner, payload, nil))
	requireDenied(t, f.request("PUT", "/api/blogs/imports/example/002/posts/note-1", nil, payload, auth))
	created := requireSuccess(t, send(files))
	id := created["id"].(string)
	pagePath := "/api/blogs/posts/" + id
	view := requireSuccess(t, f.request("GET", pagePath, admin, nil, nil))
	author := object(view["author"])
	require.Equal(t, authorID, author["user_id"])
	require.Equal(t, "外部作者", author["display_name"])
	require.NotEmpty(t, author["avatar_url"])
	require.Equal(t, 200, f.request("GET", author["avatar_url"].(string), admin, nil, nil).Status)
	require.Equal(t, "2024-12-03T02:30:00Z", view["published_at"])
	require.Equal(t, "https://example.org/original/1", view["source_url"])
	oldBlock := object(view["body"].([]interface{})[0])
	oldImage := oldBlock["url"].(string)
	require.Equal(t, pic, f.request("GET", oldImage, admin, nil, nil).Raw)
	require.Equal(t, "unchanged", requireSuccess(t, send(files))["status"])
	requireSuccess(t, f.request("PATCH", pagePath, owner, map[string]string{"visibility": "owner"}, nil))
	payload["author"] = map[string]string{"display_name": "外部作者"}
	payload["title"] = "修订"
	payload["body"] = []map[string]string{{"type": "paragraph", "text": "修订正文"}}
	require.Equal(t, 409, f.request("PUT", path, nil, payload, auth).Status)
	payload["source_updated_at"] = "2024-12-05T01:00:00Z"
	// An unrelated directory entry prevents old-image directory cleanup after COMMIT.
	oldDir := filepath.Join(f.conf.Blogs.StorageRoot, owner.ID, oldBlock["image_id"].(string))
	require.NoError(t, os.WriteFile(filepath.Join(oldDir, "keep"), nil, 0600))
	payload["body"] = []map[string]string{{"type": "paragraph", "text": "修订正文"}, {"type": "image", "file_ref": "new"}}
	newPic := blogFixtureImage(t, 81)
	require.Equal(t, map[string]interface{}{"id": id, "status": "updated"}, requireSuccess(t, send(map[string][]byte{"new": newPic})))
	revised := requireSuccess(t, f.request("GET", pagePath, owner, nil, nil))
	revisedParts := revised["body"].([]interface{})
	require.Equal(t, "修订正文", object(revisedParts[0])["text"])
	require.Equal(t, newPic, f.request("GET", object(revisedParts[1])["url"].(string), owner, nil, nil).Raw)
	require.Equal(t, 404, f.request("GET", oldImage, owner, nil, nil).Status)
	require.Equal(t, 404, f.request("GET", pagePath, admin, nil, nil).Status)
	payload["source_updated_at"] = published
	payload["body"] = []map[string]string{{"type": "paragraph", "text": "旧正文"}}
	stale := requireSuccess(t, f.request("PUT", path, nil, payload, auth))
	require.Equal(t, "unchanged", stale["status"])
	require.Equal(t, true, stale["source_newer"])
	require.Equal(t, "修订", requireSuccess(t, f.request("GET", pagePath, owner, nil, nil))["title"])
	requireSuccess(t, f.adminAction(admin, owner.ID, "blog-publish-permission", "PUT", map[string]interface{}{"effect": "deny"}))
	require.Equal(t, 403, f.request("PUT", path, nil, payload, auth).Status)
	require.Equal(t, 403, f.request("POST", "/api/blogs/posts", owner, map[string]string{}, nil).Status)
	require.Equal(t, false, requireSuccess(t, f.request("GET", "/api/blogs/posts", owner, nil, nil))["can_publish"])
	requireSuccess(t, f.request("PATCH", pagePath, owner, map[string]string{"visibility": "owner"}, nil))
	require.Equal(t, 403, f.request("PATCH", pagePath, owner, map[string]string{"visibility": "authenticated"}, nil).Status)
}
