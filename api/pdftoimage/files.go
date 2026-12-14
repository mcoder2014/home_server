package pdftoimage

import (
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mcoder2014/home_server/domain/service/accounts"
	"github.com/mcoder2014/home_server/domain/service/tempfiles"
	"github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"github.com/mcoder2014/home_server/utils/ginfmt"
)

func (h handlers) create(c *gin.Context) {
	var in struct {
		Request string            `json:"client_request_id"`
		Files   []tempfiles.Input `json:"files"`
	}
	if !decode(c, &in) {
		return
	}
	if in.Request == "" || len(in.Request) > 128 || len(in.Files) == 0 || len(in.Files) > 1000 {
		ginfmt.Fail(c, errors.ErrInvalid)
		return
	}
	out := make([]any, 0, len(in.Files))
	for _, item := range in.Files {
		f, err := h.createInput(owner(c), in.Request, item)
		if err != nil {
			msg := "无法登记文件"
			if cat, ok := err.(*errors.APIError); ok {
				msg = cat.Message
			}
			out = append(out, gin.H{"client_key": item.Key, "error": msg})
			continue
		}
		out = append(out, f)
	}
	ginfmt.Success(c, 200, gin.H{"files": out, "chunk_bytes": h.service.Files.Config.ChunkBytes})
}

func (h handlers) createInput(uid int64, request string, in tempfiles.Input) (tempfiles.File, error) {
	if in.Key == "" || len(in.Key) > 128 || len(in.Name) > 512 || strings.ContainsAny(in.Name, "/\\\x00\r\n") || in.Purpose != "pdf_to_image" || !strings.EqualFold(filepath.Ext(in.Name), ".pdf") {
		return tempfiles.File{}, errors.WithMessage(errors.ErrInvalid, "请选择 PDF 文件")
	}
	if in.Size < 1 || in.Size > h.cfg.MaxFileBytes {
		return tempfiles.File{}, errors.WithMessage(errors.ErrTooLarge, "文件为空或超过单份 PDF 大小上限")
	}
	if in.Retention != "ttl" && in.Retention != "after_use" || in.Retention == "after_use" && in.TTL != 0 || in.TTL < 0 || in.TTL > h.cfg.SourceMaxTTLSeconds {
		return tempfiles.File{}, errors.WithMessage(errors.ErrInvalid, "请检查原件保留时间")
	}
	if in.TTL == 0 {
		in.TTL = h.cfg.SourceTTLSeconds
	}
	return h.service.Files.Create(uid, request, in)
}

func (h handlers) appendChunk(c *gin.Context) {
	uid := owner(c)
	verify := func() error {
		if !accounts.DatabaseMode() {
			return nil
		}
		user, _, err := accounts.CheckSession(c.Request.Context(), c.GetString(utils.CtxKeyLoginToken), false)
		if err != nil {
			return err
		}
		if user == nil || user.ID != uid {
			return errors.ErrUnauthorized
		}
		return nil
	}
	f, err := h.service.Files.Append(uid, c.Param("id"), c.GetHeader("Content-Range"), c.GetHeader("X-Chunk-SHA256"), c.GetHeader("X-File-SHA256"), c.Request.Body, verify)
	respond(c, f, err)
}
func (h handlers) file(c *gin.Context) {
	if c.Request.Method == "DELETE" {
		respond(c, nil, h.service.Files.Delete(owner(c), c.Param("id")))
		return
	}
	f, err := h.service.Files.Get(owner(c), c.Param("id"))
	respond(c, f, err)
}
func (h handlers) download(c *gin.Context) {
	f, item, err := h.service.Download(owner(c), c.Param("id"), c.Query("preview") == "thumb")
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	defer f.Close()
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Cache-Control", "private, no-store")
	c.Header("Content-Type", mime.TypeByExtension(filepath.Ext(item.Name)))
	disposition := "attachment"
	if (c.Query("preview") == "1" || c.Query("preview") == "thumb") && strings.HasPrefix(c.Writer.Header().Get("Content-Type"), "image/") {
		disposition = "inline"
	}
	c.Header("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": item.Name}))
	http.ServeContent(c.Writer, c.Request, item.Name, time.Time{}, f)
}
