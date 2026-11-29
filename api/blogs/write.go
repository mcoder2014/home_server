package blogs

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	blog "github.com/mcoder2014/home_server/app/blogs"
	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/db"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils/ginfmt"
)

func parseJSON(raw []byte, target interface{}) error {
	if !utf8.Valid(raw) {
		return apperrors.ErrInvalid
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return apperrors.ErrInvalid
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return apperrors.ErrInvalid
	}
	return nil
}

func boundedJSON(c *gin.Context, limit int64, target interface{}) error {
	if c.ContentType() != "application/json" {
		return apperrors.ErrUnsupported
	}
	raw, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		return apperrors.ErrTooLarge
	}
	if err != nil {
		return apperrors.ErrInvalid
	}
	return parseJSON(raw, target)
}

func body(c *gin.Context, in *blog.Input) (map[string][]*multipart.FileHeader, error) {
	if c.ContentType() != "multipart/form-data" {
		return nil, boundedJSON(c, blog.MaxPayloadBytes, in)
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, blog.MaxRequestBytes)
	if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) || errors.Is(err, multipart.ErrMessageTooLarge) {
			return nil, apperrors.ErrTooLarge
		}
		return nil, apperrors.ErrInvalid
	}
	form := c.Request.MultipartForm
	if len(form.Value) != 1 || len(form.Value["payload"]) != 1 {
		return nil, apperrors.ErrInvalid
	}
	raw := form.Value["payload"][0]
	if len(raw) > blog.MaxPayloadBytes {
		return nil, apperrors.ErrTooLarge
	}
	return form.File, parseJSON([]byte(raw), in)
}

func write(c *gin.Context) {
	p := principal(c)
	ctx := ginfmt.RPCContext(c)
	var key *blog.SourceKey
	if c.Request.Method == http.MethodPut {
		if p.Kind != "application" {
			ginfmt.Fail(c, apperrors.ErrForbidden)
			return
		}
		key = &blog.SourceKey{Source: c.Param("source"), User: c.Param("external_user_id"), Post: c.Param("source_post_id")}
		if !key.Valid() {
			ginfmt.Fail(c, apperrors.ErrInvalid)
			return
		}
		// Reject an unbound app before reading uploads. The write transaction rechecks the binding.
		binding, err := dal.ReadBlogBinding(db.MasterDB().WithContext(ctx), key.Source, key.User)
		if err != nil {
			ginfmt.Fail(c, err)
			return
		}
		if binding == nil || binding.OwnerUserID != p.UserID || binding.ApplicationID != p.ApplicationID {
			ginfmt.Fail(c, apperrors.ErrForbidden)
			return
		}
	}
	denied, err := dal.BlogPermissionDenied(db.MasterDB().WithContext(ctx), p.UserID, "blogs.publish")
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	if denied {
		ginfmt.Fail(c, apperrors.WithMessage(apperrors.ErrForbidden, "该账号已被禁止发博客"))
		return
	}
	var input blog.Input
	files, err := body(c, &input)
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	prepared, err := blog.Prepare(ctx, input, key, p.UserID, files)
	if err != nil {
		ginfmt.Fail(c, err)
		return
	}
	result, err := blog.Write(ctx, p, key, prepared)
	status := http.StatusOK
	if result.Status == "created" {
		status = http.StatusCreated
	}
	respond(c, status, result, err)
}

func visibility(c *gin.Context) {
	id, ok := postID(c)
	if !ok {
		return
	}
	var in struct {
		Visibility string `json:"visibility"`
	}
	if err := boundedJSON(c, 4096, &in); err != nil {
		ginfmt.Fail(c, err)
		return
	}
	if in.Visibility != "owner" && in.Visibility != "authenticated" {
		ginfmt.Fail(c, apperrors.ErrInvalid)
		return
	}
	err := blog.SetVisibility(ginfmt.RPCContext(c), principal(c), id, in.Visibility)
	respond(c, http.StatusOK, in, err)
}
