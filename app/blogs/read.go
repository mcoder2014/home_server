package blogs

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/mcoder2014/home_server/domain/dal"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/mcoder2014/home_server/domain/model"
	"github.com/mcoder2014/home_server/domain/service/accounts"
	apperrors "github.com/mcoder2014/home_server/errors"
	"gorm.io/gorm"
)

type Cursor struct{ Published, ID int64 }

func ParseCursor(value string) (*Cursor, error) {
	if value == "" {
		return nil, nil
	}
	stamp, tail, ok := strings.Cut(value, ":")
	if !ok {
		return nil, apperrors.ErrInvalid
	}
	when, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return nil, apperrors.ErrInvalid
	}
	id, err := strconv.ParseInt(tail, 10, 64)
	if err != nil || id <= 0 {
		return nil, apperrors.ErrInvalid
	}
	return &Cursor{when, id}, nil
}

func visiblePost(ctx context.Context, id, viewer int64) (Post, error) {
	var post Post
	err := db.MasterDB().WithContext(ctx).Table(table).Select(postColumns).
		Where("id = ? AND (visibility = ? OR owner_user_id = ?)", id, "authenticated", viewer).Take(&post).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return post, apperrors.ErrNotFound
	}
	return post, err
}

func viewOf(post Post, viewer int64, author model.UserDisplay) (View, error) {
	view := View{ID: post.ID, Title: post.Title, Visibility: post.Visibility, IsOwner: post.OwnerUserID == viewer, SourceURL: post.SourceURL, PublishedAt: time.UnixMicro(post.PublishedAt).UTC(), Author: author}
	var body []Block
	if err := json.Unmarshal([]byte(post.BodyJSON), &body); err != nil {
		return View{}, err
	}
	for _, part := range body {
		block := PublicBlock{Type: part.Type, Text: part.Text, Label: part.Label, ImageID: part.ImageID}
		if part.Type == "image" {
			block.URL = "/api/blogs/posts/" + strconv.FormatInt(post.ID, 10) + "/images/" + part.ImageID
		}
		view.Body = append(view.Body, block)
	}
	return view, nil
}

func Get(ctx context.Context, id, viewer int64) (View, error) {
	post, err := visiblePost(ctx, id, viewer)
	if err != nil {
		return View{}, err
	}
	authors, err := accounts.DisplayUsers(ctx, []int64{post.AuthorUserID})
	if err != nil {
		return View{}, err
	}
	return viewOf(post, viewer, authors[post.AuthorUserID])
}

func Image(ctx context.Context, id, viewer int64, imageID string) (Block, error) {
	post, err := visiblePost(ctx, id, viewer)
	if err != nil {
		return Block{}, err
	}
	var parts []Block
	if err = json.Unmarshal([]byte(post.BodyJSON), &parts); err != nil {
		return Block{}, err
	}
	for _, part := range parts {
		if part.Type == "image" && part.ImageID == imageID {
			return part, nil
		}
	}
	return Block{}, apperrors.ErrNotFound
}

// Both branches use their own covering index. Merge at most two pages of narrow
// keys before fetching article bodies. Equal publication times use descending id.
func pageRows(database *gorm.DB, viewer int64, cursor *Cursor, limit int) ([]Post, error) {
	var args []interface{}
	rangeSQL := ""
	if cursor != nil {
		rangeSQL = " AND (published_at < ? OR (published_at = ? AND id < ?))"
	}
	tail := " ORDER BY published_at DESC, id DESC LIMIT ?"
	public := "SELECT id, published_at FROM blog_posts WHERE visibility = 'authenticated'" + rangeSQL + tail
	private := "SELECT id, published_at FROM blog_posts WHERE owner_user_id = ? AND visibility = 'owner'" + rangeSQL + tail
	if cursor != nil {
		args = append(args, cursor.Published, cursor.Published, cursor.ID)
	}
	args = append(args, limit, viewer)
	if cursor != nil {
		args = append(args, cursor.Published, cursor.Published, cursor.ID)
	}
	args = append(args, limit, limit)
	query := "SELECT b.id, b.owner_user_id, b.author_user_id, b.title, b.body_json, b.visibility, b.source_url, b.published_at " +
		"FROM blog_posts b JOIN (SELECT id,published_at FROM ((" + public + ") UNION ALL (" + private + ")) candidates " +
		"ORDER BY published_at DESC,id DESC LIMIT ?) page ON b.id=page.id ORDER BY page.published_at DESC,page.id DESC"
	var posts []Post
	err := database.Raw(query, args...).Scan(&posts).Error
	return posts, err
}

func List(ctx context.Context, viewer int64, cursor *Cursor, limit int) (Page, error) {
	dbctx := db.MasterDB().WithContext(ctx)
	denied, err := dal.BlogPermissionDenied(dbctx, viewer, "blogs.publish")
	if err != nil {
		return Page{}, err
	}
	page := Page{Items: []View{}, CanPublish: !denied}
	rows, err := pageRows(dbctx, viewer, cursor, limit+1)
	if err != nil {
		return Page{}, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		page.NextCursor = strconv.FormatInt(last.PublishedAt, 10) + ":" + strconv.FormatInt(last.ID, 10)
	}
	ids := make([]int64, 0, len(rows))
	for _, p := range rows {
		ids = append(ids, p.AuthorUserID)
	}
	authors, err := accounts.DisplayUsers(ctx, ids)
	if err != nil {
		return Page{}, err
	}
	for _, p := range rows {
		view, e := viewOf(p, viewer, authors[p.AuthorUserID])
		if e != nil {
			return Page{}, e
		}
		page.Items = append(page.Items, view)
	}
	return page, nil
}
