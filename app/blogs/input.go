package blogs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/mcoder2014/home_server/domain/service/accounts"
	"github.com/mcoder2014/home_server/domain/service/fileshare"
	"github.com/mcoder2014/home_server/domain/service/manuals"
	apperrors "github.com/mcoder2014/home_server/errors"
	"github.com/mcoder2014/home_server/utils"
	"github.com/mcoder2014/home_server/utils/log"
	_ "golang.org/x/image/webp"
)

var fileTypes = map[string]string{"jpeg": "image/jpeg", "png": "image/png", "gif": "image/gif", "webp": "image/webp"}
var imageDecoders = make(chan struct{}, 2)

// Prepared tracks exclusively owned uploads until the article transaction has a known outcome.
type Prepared struct {
	Input  Input
	Blocks []Block
	Avatar []byte
	Hash   string
	Keys   []string
}

func validIDPart(s string, limit int) bool {
	if s == "" || len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool { return r == '/' || r == '\\' || unicode.IsSpace(r) || unicode.IsControl(r) }) < 0
}

func (k SourceKey) Valid() bool {
	return accounts.ValidBlogSource(k.Source, k.User) && validIDPart(k.Post, 191)
}

func validateInput(in *Input, key *SourceKey) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Visibility == "" {
		in.Visibility = "authenticated"
	}
	if (in.Visibility != "authenticated" && in.Visibility != "owner") || utf8.RuneCountInString(in.Title) > 255 {
		return apperrors.ErrInvalid
	}
	if len(in.Body) == 0 {
		return apperrors.WithMessage(apperrors.ErrUnprocessable, "请填写正文或选择配图")
	}
	if key == nil {
		if !manuals.ValidRequestID(in.ClientRequestID) || in.Author != nil || in.PublishedAt != nil || in.SourceUpdatedAt != nil || in.SourceURL != "" {
			return apperrors.ErrInvalid
		}
		return nil
	}
	if in.ClientRequestID != "" || in.Author == nil || in.PublishedAt == nil || in.SourceUpdatedAt == nil {
		return apperrors.ErrInvalid
	}
	in.Author.DisplayName = strings.TrimSpace(in.Author.DisplayName)
	if in.Author.DisplayName == "" || utf8.RuneCountInString(in.Author.DisplayName) > 64 || len(in.SourceURL) > 2048 {
		return apperrors.ErrInvalid
	}
	link, err := url.Parse(in.SourceURL)
	if err != nil || (link.Scheme != "https" && link.Scheme != "http") || link.Hostname() == "" || link.User != nil {
		return apperrors.ErrInvalid
	}
	return nil
}

func readFile(header *multipart.FileHeader, limit int64) ([]byte, error) {
	if header.Size > limit {
		return nil, apperrors.ErrTooLarge
	}
	file, err := header.Open()
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, apperrors.ErrTooLarge
	}
	return raw, nil
}

// Limit concurrent full decodes while keeping file I/O outside the decoder slot.
func photoContentType(raw []byte) (string, error) {
	info, format, err := image.DecodeConfig(bytes.NewReader(raw))
	kind, ok := fileTypes[format]
	if err != nil || !ok || info.Width <= 0 || info.Height <= 0 || info.Width > manuals.MaxImagePixels/info.Height {
		return "", apperrors.WithMessage(apperrors.ErrUnprocessable, "图片须为有效的 JPEG、PNG、GIF 或 WebP")
	}
	imageDecoders <- struct{}{}
	defer func() { <-imageDecoders }()
	_, _, err = image.Decode(bytes.NewReader(raw))
	if err != nil {
		return "", apperrors.WithMessage(apperrors.ErrUnprocessable, "配图无法完整解码")
	}
	return kind, nil
}

func stageImage(owner int64, header *multipart.FileHeader) (Block, error) {
	raw, err := readFile(header, MaxPhotoBytes)
	if err != nil {
		return Block{}, err
	}
	kind, err := photoContentType(raw)
	if err != nil {
		return Block{}, err
	}
	id := utils.GenInt64ID()
	conf := Storage()
	saved, err := fileshare.StoreUpload(&conf, owner, id, bytes.NewReader(raw))
	if err != nil {
		return Block{}, err
	}
	return Block{Type: "image", ImageID: strconv.FormatInt(id, 10), StorageKey: saved.StorageKey, ContentType: kind, Digest: saved.SHA256}, nil
}

// Prepare validates the request and stages referenced files before acquiring the owner's database lock.
// An image can appear twice in a post. The multipart field and private file are read only once.
func Prepare(ctx context.Context, in Input, key *SourceKey, owner int64, files map[string][]*multipart.FileHeader) (out *Prepared, err error) {
	if err = validateInput(&in, key); err != nil {
		return nil, err
	}
	p := &Prepared{Input: in}
	defer func() {
		if err != nil {
			removeMedia(ctx, p.Keys)
		}
	}()
	used := make(map[string]bool)
	photos := make(map[string]Block)
	canonical := make([]InputBlock, 0, len(in.Body))
	for _, part := range in.Body {
		switch part.Type {
		case "paragraph", "quote":
			if part.FileRef != "" || part.Label != "" {
				return nil, apperrors.ErrInvalid
			}
			if strings.TrimSpace(part.Text) == "" {
				continue
			}
			p.Blocks = append(p.Blocks, Block{Type: part.Type, Text: part.Text})
			canonical = append(canonical, part)
		case "image":
			if part.Text != "" || !validIDPart(part.FileRef, 255) || len(files[part.FileRef]) != 1 || utf8.RuneCountInString(part.Label) > 255 {
				return nil, apperrors.WithMessage(apperrors.ErrUnprocessable, "图片引用与上传文件不匹配")
			}
			img, ok := photos[part.FileRef]
			if !ok {
				img, err = stageImage(owner, files[part.FileRef][0])
				if err != nil {
					return nil, err
				}
				p.Keys = append(p.Keys, img.StorageKey)
				photos[part.FileRef] = img
			}
			used[part.FileRef] = true
			img.Label = part.Label
			p.Blocks = append(p.Blocks, img)
			canonical = append(canonical, InputBlock{Type: "image", FileRef: img.Digest, Label: part.Label})
		default:
			return nil, apperrors.ErrUnprocessable
		}
	}
	if len(p.Blocks) == 0 {
		return nil, apperrors.ErrUnprocessable
	}
	if in.Author != nil && in.Author.AvatarFile != "" {
		ref := in.Author.AvatarFile
		if !validIDPart(ref, 255) || len(files[ref]) != 1 {
			return nil, apperrors.WithMessage(apperrors.ErrUnprocessable, "缺少作者头像文件")
		}
		raw, e := readFile(files[ref][0], accounts.AvatarInputLimit)
		if e != nil {
			return nil, e
		}
		p.Avatar, e = accounts.NormalizeAvatar(raw)
		if e != nil {
			return nil, e
		}
		used[ref] = true
	}
	if len(used) != len(files) {
		return nil, apperrors.WithMessage(apperrors.ErrUnprocessable, "包含未引用的上传文件")
	}
	var when int64
	visibility := in.Visibility
	if key != nil {
		when = in.PublishedAt.UnixMicro()
		visibility = ""
	}
	encoded, e := json.Marshal([]interface{}{in.Title, canonical, in.SourceURL, when, visibility})
	if e != nil {
		return nil, e
	}
	digest := sha256.Sum256(encoded)
	p.Hash = hex.EncodeToString(digest[:])
	return p, nil
}

// Orphaned files can be reconciled offline. Report cleanup failures without
// changing the article result or exposing private storage keys in the log.
func removeMedia(ctx context.Context, keys []string) {
	conf := Storage()
	for _, key := range keys {
		// OpenStoredFile validates the key and resolves it within this private root.
		file, _, err := fileshare.OpenStoredFile(&conf, key)
		if errors.Is(err, fileshare.ErrNotFound) {
			continue
		}
		if err == nil {
			name := file.Name()
			err = file.Close()
			if err == nil {
				err = os.Remove(name)
			}
			if err == nil {
				// Each staged image owns its own ID directory, including on replay.
				err = os.Remove(filepath.Dir(name))
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			var pathErr *os.PathError
			if errors.As(err, &pathErr) {
				err = pathErr.Err
			}
			log.Ctx(ctx).WithError(err).Warn("blog image cleanup incomplete")
		}
	}
}
