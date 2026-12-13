package webprojects

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mcoder2014/home_server/api/middleware"
	"github.com/mcoder2014/home_server/data"
	"github.com/mcoder2014/home_server/domain/service/accounts"
	service "github.com/mcoder2014/home_server/domain/service/webprojects"
	"github.com/mcoder2014/home_server/utils/ginfmt"
)

func InitRouter() error {
	data.AddRoute(http.MethodGet, "/api/web-share/container.js", containerScript)
	data.AddRoute(http.MethodGet, "/api/web-share/:id/view-context", requireModule, commentContext)
	for _, suffix := range []string{"", "/:thread_id", "/:thread_id/events"} {
		data.AddRoute(http.MethodGet, "/api/web-share/:id/comment-threads"+suffix, requireModule, comments)
	}
	for _, suffix := range []string{"", "/:thread_id/replies", "/:thread_id/resolve", "/:thread_id/delete", "/:thread_id/reopen", "/:thread_id/reanchor"} {
		data.AddRoute(http.MethodPost, "/api/web-share/:id/comment-threads"+suffix, requireModule, comments)
	}
	read := middleware.RequireIdentity("web-projects:read", false)
	write := middleware.RequireIdentity("web-projects:write", false)
	for _, prefix := range []string{"/api/web-share", "/api/web-projects"} {
		data.AddRoute(http.MethodGet, prefix, requireModule, read, listProjects)
		data.AddRoute(http.MethodPost, prefix, requireModule, write, createProject)
		data.AddRoute(http.MethodGet, prefix+"/library", requireModule, read, requireLibrary, listLibrary)
		data.AddRoute(http.MethodGet, prefix+"/folders", requireModule, read, requireLibrary, listFolders)
		data.AddRoute(http.MethodPost, prefix+"/folders", requireModule, write, requireLibrary, changeFolder)
		data.AddRoute(http.MethodPatch, prefix+"/folders/:id", requireModule, write, requireLibrary, changeFolder)
		data.AddRoute(http.MethodDelete, prefix+"/folders/:id", requireModule, write, requireLibrary, changeFolder)
		data.AddRoute(http.MethodPut, prefix+"/:id/folder", requireModule, write, requireLibrary, moveProject)
		data.AddRoute(http.MethodGet, prefix+"/eligible-users", requireModule, read, eligibleUsers)
		data.AddRoute(http.MethodGet, prefix+"/:id", requireModule, read, getProject)
		data.AddRoute(http.MethodGet, prefix+"/:id/password", requireModule, read, getProjectPassword)
		data.AddRoute(http.MethodPut, prefix+"/:id/password", requireModule, write, putProjectPassword)
		data.AddRoute(http.MethodPost, prefix+"/:id/unlock", requireModule, unlockProject)
		data.AddRoute(http.MethodGet, prefix+"/:id/stats", requireModule, read, projectStatistics)
		data.AddRoute(http.MethodPatch, prefix+"/:id", requireModule, write, updateProject)
		data.AddRoute(http.MethodPost, prefix+"/:id/disable", requireModule, write, disableProject)
		data.AddRoute(http.MethodDelete, prefix+"/:id", requireModule, write, deleteProject)
		data.AddRoute(http.MethodPost, prefix+"/:id/restore", requireModule, write, restoreProject)
		data.AddRoute(http.MethodPost, prefix+"/:id/releases", requireModule, write, uploadRelease)
		data.AddRoute(http.MethodGet, prefix+"/:id/releases", requireModule, read, listReleases)
		data.AddRoute(http.MethodPost, prefix+"/:id/publish", requireModule, write, publishRelease)
		data.AddRoute(http.MethodGet, prefix+"/:id/releases/:release_id/download", requireModule, read, downloadRelease)
	}
	data.AddRouteV2([]string{http.MethodGet, http.MethodHead}, []string{"/p/:slug", "/p/:slug/*path"}, requireModule, serveProjectContent)
	return nil
}

// requireModule 逐请求检查网页托管模块；内容路径关闭时返回不可见结果，管理请求使用功能关闭错误。
func requireModule(c *gin.Context) {
	middleware.EnableReadSnapshot(c)
	enabled, err := accounts.ModuleEnabled(c.Request.Context(), "web_projects")
	if err != nil {
		ginfmt.Fail(c, service.ErrDependency)
		c.Abort()
		return
	}
	if !enabled {
		if strings.HasPrefix(c.Request.URL.Path, "/p/") {
			contentNotFound(c)
		} else {
			ginfmt.Fail(c, service.ErrForbidden)
		}
		c.Abort()
		return
	}
	c.Next()
}
