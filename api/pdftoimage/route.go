package pdftoimage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mcoder2014/home_server/api/middleware"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/data"
	"github.com/mcoder2014/home_server/domain/model"
	"github.com/mcoder2014/home_server/domain/service/accounts"
	"github.com/mcoder2014/home_server/domain/service/pdftoimage"
	"github.com/mcoder2014/home_server/domain/service/tempfiles"
	"github.com/mcoder2014/home_server/domain/service/webprojects"
	"github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"github.com/mcoder2014/home_server/utils/ginfmt"
)

type handlers struct {
	service *pdftoimage.Service
	cfg     config.PDFToImageConfig
}

func validate(c config.Config) error {
	t, p := c.TempFiles, c.PDFToImage
	if !t.Enabled || t.ChunkBytes < 1 || t.ChunkBytes > 16<<20 || t.UploadTTLHours < 1 || p.MaxFileBytes < 1 || p.MaxPages < 1 || p.MaxPages > 100000 ||
		p.MaxDPI < 36 || p.MaxImagePixels < 1 || p.MaxImagePixels > 1e9 || p.MaxPNGEdge < 1 || p.MaxPNGEdge > 1000000 ||
		p.RenderWorkers < 1 || p.PreviewWorkers < 1 || p.MaxPendingExportsPerUser < 1 || p.StallTimeoutSeconds < 1 ||
		p.SourceTTLSeconds < 1 || p.SourceMaxTTLSeconds < p.SourceTTLSeconds || p.ResultTTLSeconds < 1 ||
		!filepath.IsAbs(p.SandboxPath) || p.ToolsRoot != "" && !filepath.IsAbs(p.ToolsRoot) {
		return fmt.Errorf("invalid temp_files or pdf_to_image configuration")
	}
	roots := []string{c.WebDAV.SharePath, c.WebProjects.StorageRoot, c.Manuals.StorageRoot, c.FileSharing.StorageRoot, c.Blogs.StorageRoot}
	var device uint64
	for i, dir := range []string{t.StorageRoot, p.WorkRoot} {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
			return fmt.Errorf("invalid PDF storage directory")
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil || resolved != dir {
			return fmt.Errorf("PDF storage must not use symlinks")
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("PDF storage requires a private directory")
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || (i > 0 && device != uint64(stat.Dev)) {
			return fmt.Errorf("temp_files and pdf_to_image must use the same filesystem")
		}
		device = uint64(stat.Dev)
		for _, other := range roots {
			if err = webprojects.ValidateStorageIsolation(dir, other); err != nil {
				return fmt.Errorf("PDF storage overlaps existing storage: %w", err)
			}
		}
		roots = append(roots, dir)
	}
	return nil
}

func InitRouter() error {
	c := config.Global()
	if !c.PDFToImage.Enabled {
		return nil
	}
	if err := validate(c); err != nil {
		return err
	}
	files, err := tempfiles.Open(c.TempFiles)
	if err != nil {
		return err
	}
	active := func(owner int64) bool {
		if !accounts.DatabaseMode() {
			return true
		}
		user, err := accounts.GetByID(context.Background(), owner)
		return err == nil && user != nil && user.Status == model.AccountActive && !user.MustChangePassword
	}
	svc, err := pdftoimage.New(c.PDFToImage, files, active)
	if err != nil {
		return err
	}
	h := handlers{service: svc, cfg: c.PDFToImage}
	h.register()
	svc.Start()
	return nil
}

func (h handlers) register() {
	add := func(method, path string, fn gin.HandlerFunc) {
		chain := []gin.HandlerFunc{middleware.RequireAccount(false, false)}
		if method != http.MethodGet && method != http.MethodHead {
			chain = append(chain, middleware.BrowserWrite())
		}
		data.AddRoute(method, path, append(chain, fn)...)
	}
	const files = "/api/temp-files"
	const pdf = "/api/pdf/to_image"
	add("POST", files, h.create)
	add("PUT", files+"/:id/content", h.appendChunk)
	add("GET", files+"/:id", h.file)
	add("DELETE", files+"/:id", h.file)
	add("GET", files+"/:id/content", h.download)
	add("HEAD", files+"/:id/content", h.download)
	add("POST", pdf+"/inspect", h.inspect)
	add("GET", pdf+"/thumbnails/:id/:page", h.thumbnail)
	add("POST", pdf+"/preview", h.preview)
	add("POST", pdf+"/exports", h.submit)
	add("GET", pdf+"/exports", h.list)
	add("GET", pdf+"/exports/:id", h.find)
	add("DELETE", pdf+"/exports/:id", h.find)
	add("POST", pdf+"/exports/:id/cancel", h.find)
}

func owner(c *gin.Context) int64 {
	principal := c.MustGet(utils.CtxKeyPrincipal).(*utils.Principal)
	return principal.UserID
}

func decode(c *gin.Context, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		ginfmt.Fail(c, errors.WithMessage(errors.ErrInvalid, "请求参数不完整或格式错误"))
		return false
	}
	return true
}
func respond(c *gin.Context, v any, err error) {
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	ginfmt.Success(c, 200, v)
}
func (h handlers) inspect(c *gin.Context) {
	var in struct {
		Source   string `json:"source_temp_file_id"`
		Password string `json:"password"`
		From     int    `json:"from"`
		Limit    int    `json:"limit"`
	}
	if !decode(c, &in) {
		return
	}
	doc, err := h.service.Inspect(c.Request.Context(), owner(c), in.Source, in.Password)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	if in.From == 0 {
		in.From = 1
	}
	if in.From < 1 || in.From > doc.Count || in.Limit < 0 {
		ginfmt.Fail(c, errors.ErrInvalid)
		return
	}
	start, end := in.From-1, doc.Count
	if in.Limit > 0 && in.Limit < end-start {
		end = start + in.Limit
	}
	doc.Papers = doc.Papers[start:end]
	ginfmt.Success(c, 200, doc)
}
func (h handlers) thumbnail(c *gin.Context) {
	n, err := strconv.Atoi(c.Param("page"))
	if err != nil || n < 1 {
		ginfmt.Fail(c, errors.ErrInvalid)
		return
	}
	f, err := h.service.Thumbnail(c.Request.Context(), owner(c), c.Param("id"), n)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	defer f.Close()
	c.Header("Content-Type", "image/jpeg")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	http.ServeContent(c.Writer, c.Request, "page.jpg", time.Time{}, f)
}
func (h handlers) preview(c *gin.Context) {
	var o pdftoimage.Options
	if !decode(c, &o) {
		return
	}
	_, p, err := h.service.Preview(c.Request.Context(), owner(c), o)
	respond(c, p, err)
}
func (h handlers) submit(c *gin.Context) {
	var o pdftoimage.Options
	if !decode(c, &o) {
		return
	}
	e, err := h.service.Submit(c.Request.Context(), owner(c), o)
	if err == errors.ErrRateLimited {
		c.Header("Cache-Control", "no-store")
		c.JSON(429, gin.H{"code": errors.ErrorCodeRateLimited, "message": "待处理任务已达上限，本次尚未提交", "data": gin.H{"reason": "PDF_TO_IMAGE_QUEUE_FULL", "pending_count": h.cfg.MaxPendingExportsPerUser, "pending_limit": h.cfg.MaxPendingExportsPerUser}})
		return
	}
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	ginfmt.Success(c, 202, e)
}
func (h handlers) list(c *gin.Context) {
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "20"))
	if err != nil || limit < 1 || limit > 100 {
		ginfmt.Fail(c, errors.ErrInvalid)
		return
	}
	ginfmt.Success(c, 200, h.service.List(owner(c), c.Query("client_request_id"), c.Query("cursor"), limit))
}
func (h handlers) find(c *gin.Context) {
	action := map[string]string{"GET": "get", "POST": "cancel", "DELETE": "delete"}[c.Request.Method]
	e, err := h.service.Find(owner(c), c.Param("id"), action)
	respond(c, e, err)
}
