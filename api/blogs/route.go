package blogs

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/mcoder2014/home_server/api/middleware"
	blog "github.com/mcoder2014/home_server/app/blogs"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/data"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/service/fileshare"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"github.com/mcoder2014/home_server/utils/ginfmt"
)

func InitRouter() error {
	user := middleware.RequireIdentity("", true)
	data.AddRoute(http.MethodGet, "/api/blogs/posts", enabled, user, list)
	data.AddRoute(http.MethodPost, "/api/blogs/posts", enabled, user, write)
	data.AddRoute(http.MethodGet, "/api/blogs/posts/:id", enabled, user, get)
	data.AddRoute(http.MethodPatch, "/api/blogs/posts/:id", enabled, user, visibility)
	data.AddRouteV2([]string{http.MethodGet, http.MethodHead}, []string{"/api/blogs/posts/:id/images/:image_id"}, enabled, user, serveImage)
	data.AddRoute(http.MethodPut, "/api/blogs/imports/:source/:external_user_id/posts/:source_post_id", enabled, middleware.RequireIdentity("blogs:import", false), write)
	return nil
}

func enabled(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if !config.Global().Blogs.Enabled {
		ginfmt.Fail(c, apperrors.ErrNotFound)
		c.Abort()
		return
	}
	if db.MasterDB() == nil {
		ginfmt.Fail(c, apperrors.ErrDependency)
		c.Abort()
		return
	}
	c.Next()
}

func principal(c *gin.Context) *utils.Principal {
	return c.MustGet(utils.CtxKeyPrincipal).(*utils.Principal)
}

func respond(c *gin.Context, status int, value interface{}, err error) {
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	ginfmt.Success(c, status, value)
}

func postID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		ginfmt.Fail(c, apperrors.ErrInvalid)
		return 0, false
	}
	return id, true
}

func list(c *gin.Context) {
	cursor, err := blog.ParseCursor(c.Query("cursor"))
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if err != nil || limit < 1 || limit > 100 {
		ginfmt.Fail(c, apperrors.ErrInvalid)
		return
	}
	result, err := blog.List(ginfmt.RPCContext(c), principal(c).UserID, cursor, limit)
	respond(c, http.StatusOK, result, err)
}

func get(c *gin.Context) {
	id, ok := postID(c)
	if !ok {
		return
	}
	result, err := blog.Get(ginfmt.RPCContext(c), id, principal(c).UserID)
	respond(c, http.StatusOK, result, err)
}

func serveImage(c *gin.Context) {
	id, ok := postID(c)
	if !ok {
		return
	}
	block, err := blog.Image(ginfmt.RPCContext(c), id, principal(c).UserID, c.Param("image_id"))
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	conf := blog.Storage()
	file, info, err := fileshare.OpenStoredFile(&conf, block.StorageKey)
	if err != nil {
		ginfmt.Fail(c, apperrors.ErrDependency)
		return
	}
	defer file.Close()
	c.Header("Content-Type", block.ContentType)
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(c.Writer, c.Request, block.ImageID, info.ModTime(), file)
}
