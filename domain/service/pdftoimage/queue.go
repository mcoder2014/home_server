package pdftoimage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/service/tempfiles"
	"github.com/mcoder2014/home_server/errors"
)

type Export struct {
	ID      string    `json:"pdf_to_image_export_id"`
	Owner   int64     `json:"owner,string"`
	Request string    `json:"client_request_id"`
	Name    string    `json:"name"`
	Status  string    `json:"status"`
	Done    int       `json:"done"`
	Total   int       `json:"total"`
	Message string    `json:"message,omitempty"`
	Created time.Time `json:"created_at"`
	Expires time.Time `json:"expires_at"`
	Outputs []Output  `json:"outputs,omitempty"`
}
type record struct {
	Export
	Options Options  `json:"options"`
	Hash    [32]byte `json:"hash"`
	cancel  context.CancelFunc
	doc     Document
	plan    Plan
}
type QueueInfo struct {
	Pending int `json:"pending_count"`
	Limit   int `json:"pending_limit"`
}
type Listing struct {
	QueueInfo
	Items []Export `json:"items"`
	Next  string   `json:"next_cursor,omitempty"`
}

type Service struct {
	Files   *tempfiles.Store
	cfg     config.PDFToImageConfig
	active  func(int64) bool
	preview chan struct{}
	docs    sync.Map
	mu      sync.Mutex
	cond    *sync.Cond
	records map[string]*record
	ready   map[string]string
	pending map[int64]int
	byUser  map[int64][]*record
	order   []int64
}

func New(c config.PDFToImageConfig, files *tempfiles.Store, active func(int64) bool) (*Service, error) {
	s := &Service{cfg: c, Files: files, active: active, preview: make(chan struct{}, c.PreviewWorkers), records: map[string]*record{}, ready: map[string]string{}, pending: map[int64]int{}, byUser: map[int64][]*record{}}
	s.cond = sync.NewCond(&s.mu)
	if info, err := os.Stat(c.SandboxPath); err != nil || info.IsDir() || info.Mode()&0111 == 0 {
		return nil, fmt.Errorf("pdf_to_image requires pdf-render-sandbox")
	}
	for _, tool := range []string{"prlimit", "pdfinfo", "pdftocairo", "qpdf", "vips"} {
		if info, err := os.Stat(s.tool(tool)); err != nil || info.Mode()&0111 == 0 {
			return nil, fmt.Errorf("pdf_to_image requires %s", tool)
		}
	}
	if err := s.restore(); err != nil {
		return nil, err
	}
	return s, nil
}
func (s *Service) Start() {
	for i := 0; i < s.cfg.RenderWorkers; i++ {
		go s.worker()
	}
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		for now := range ticker.C {
			if err := s.Clean(now); err != nil {
				log.Printf("pdf_to_image cleanup failed: %T", err)
			}
		}
	}()
}

func (s *Service) paths(e Export) (string, string) {
	owner := strconv.FormatInt(e.Owner, 10)
	return filepath.Join(s.cfg.WorkRoot, owner, "exports", e.ID), filepath.Join(s.Files.Config.StorageRoot, owner, e.ID)
}

func (s *Service) existing(owner int64, request string, hash [32]byte) (Export, error) {
	for _, r := range s.records {
		if r.Owner != owner || r.Request != request || expired(r.Export, time.Now()) {
			continue
		}
		if r.Hash != hash {
			return Export{}, errors.WithMessage(errors.ErrConflict, "同一请求的参数已改变，请重新提交")
		}
		return r.Export, nil
	}
	if s.pending[owner] >= s.cfg.MaxPendingExportsPerUser {
		return Export{}, errors.ErrRateLimited
	}
	return Export{}, nil
}
func (s *Service) Preview(ctx context.Context, owner int64, o Options) (Document, Plan, error) {
	d, err := s.Inspect(ctx, owner, o.Source, "")
	if err != nil {
		return Document{}, Plan{}, err
	}
	p, err := Layout(o, d.Papers, s.cfg)
	return d, p, err
}

func (s *Service) Submit(ctx context.Context, owner int64, o Options) (Export, error) {
	if o.Request == "" || len(o.Request) > 128 {
		return Export{}, errors.ErrInvalid
	}
	body, err := json.Marshal(o)
	if err != nil {
		return Export{}, err
	}
	hash := sha256.Sum256(body)
	s.mu.Lock()
	e, err := s.existing(owner, o.Request, hash)
	s.mu.Unlock()
	if err != nil || e.ID != "" {
		return e, err
	}
	doc, plan, err := s.Preview(ctx, owner, o)
	if err != nil {
		return Export{}, err
	}
	if o.Mode != "separate" && !reflect.DeepEqual(plan.Segments, o.Segments) {
		return Export{}, errors.WithMessage(errors.ErrConflict, "请重新预览并确认分段")
	}
	// Recheck after parsing: other devices may have taken the last slot.
	s.mu.Lock()
	defer s.mu.Unlock()
	if e, err = s.existing(owner, o.Request, hash); err != nil || e.ID != "" {
		return e, err
	}
	f, err := s.Files.Pin(owner, o.Source, purpose, true)
	if err != nil {
		return Export{}, err
	}
	e = Export{ID: "p2i_" + uuid.NewString(), Owner: owner, Request: o.Request, Name: f.Name, Status: "queued", Created: time.Now().UTC(), Total: len(o.Pages)}
	r := &record{Export: e, Options: o, Hash: hash, doc: doc, plan: plan}
	dir, _ := s.paths(e)
	if err = os.MkdirAll(dir, 0700); err == nil {
		err = tempfiles.SaveJSON(filepath.Join(dir, "pdf_to_image_export.json"), r)
	}
	if err != nil {
		if releaseErr := s.Files.Release(o.Source, true, false); releaseErr != nil {
			return Export{}, releaseErr
		}
		return Export{}, err
	}
	s.records[e.ID] = r
	s.pending[owner]++
	if len(s.byUser[owner]) == 0 {
		s.order = append(s.order, owner)
	}
	s.byUser[owner] = append(s.byUser[owner], r)
	s.cond.Signal()
	return e, nil
}

func (s *Service) take() (*record, context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.order) == 0 {
		s.cond.Wait()
	}
	owner := s.order[0]
	s.order = s.order[1:]
	q := s.byUser[owner]
	r := q[0]
	q[0] = nil
	s.byUser[owner] = q[1:]
	if len(q) > 1 {
		s.order = append(s.order, owner)
	} else {
		delete(s.byUser, owner)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.Status, r.cancel = "running", cancel
	return r, ctx
}
func (s *Service) worker() {
	for {
		r, ctx := s.take()
		results, err := s.run(ctx, r)
		s.mu.Lock()
		status, message := "completed", ""
		if ctx.Err() != nil {
			status = "cancelled"
		} else if err != nil {
			status, message = "failed", "转换未完成，请检查文件后重新导出"
			if typed, ok := err.(*errors.APIError); ok {
				message = typed.Message
			}
			log.Printf("pdf_to_image %s failed: %T", r.ID, err)
		}
		r.cancel()
		s.finish(r, status, message, results)
		s.mu.Unlock()
	}
}
func (s *Service) run(ctx context.Context, r *record) ([]Output, error) {
	if !s.active(r.Owner) {
		return nil, errors.ErrForbidden
	}
	dir, dst := s.paths(Export{Owner: r.Owner, ID: r.ID})
	work := filepath.Join(dir, "work")
	if err := os.Mkdir(work, 0700); err != nil {
		return nil, err
	}
	progress := func(_ int) { s.mu.Lock(); r.Done++; s.mu.Unlock() }
	outputs := make([]Output, 0, len(r.plan.Sheets)+1)
	ext := map[string]string{"jpeg": "jpg", "png": "png", "webp": "webp"}[r.Options.Format]
	for _, sheet := range r.plan.Sheets {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		item, err := s.encode(ctx, work, sheet, r.Options, ext, r.doc, progress)
		if err != nil {
			return nil, err
		}
		suffix := "." + ext
		if len(r.plan.Sheets) > 1 {
			// A split long image takes the original page number of its first tile.
			suffix = "-" + strconv.Itoa(item.Pages[0]) + suffix
		}
		item.Name = outputFilename(r.Name, suffix)
		outputs = append(outputs, item)
	}
	if r.Options.Zip && len(outputs) > 1 {
		zipped, err := archive(ctx, work, outputs)
		if err != nil {
			return nil, err
		}
		zipped.Name = outputFilename(r.Name, ".zip")
		outputs = append(outputs, zipped)
	}
	if !s.active(r.Owner) {
		return nil, errors.ErrForbidden
	}
	if err := os.Rename(work, dst); err != nil {
		return nil, err
	}
	return outputs, nil
}

// finish runs once under mu, after the renderer has stopped. Publish only after the manifest commits.
func (s *Service) finish(r *record, status, message string, outputs []Output) {
	dir, dst := s.paths(r.Export)
	r.Status, r.Message = status, message
	r.Expires = time.Now().UTC().Add(time.Duration(s.cfg.ResultTTLSeconds) * time.Second)
	if status == "completed" {
		r.Outputs = outputs
	}
	r.cancel, r.doc, r.plan = nil, Document{}, Plan{}
	s.pending[r.Owner]--
	if s.pending[r.Owner] == 0 {
		delete(s.pending, r.Owner)
	}
	if err := tempfiles.SaveJSON(filepath.Join(dir, "pdf_to_image_export.json"), r); err != nil {
		r.Status, r.Outputs, r.Message = "failed", nil, "无法保存导出清单"
	}
	if r.Status == "completed" {
		for _, out := range outputs {
			s.ready[out.ID] = r.ID
		}
	} else {
		for _, path := range []string{dst, filepath.Join(dir, "work")} {
			if err := os.RemoveAll(path); err != nil {
				log.Printf("pdf_to_image cleanup %s: %T", r.ID, err)
			}
		}
	}
	if err := s.Files.Release(r.Options.Source, true, true); err != nil {
		log.Printf("pdf_to_image release %s: %T", r.ID, err)
	}
}
func expired(e Export, now time.Time) bool {
	return !e.Expires.IsZero() && !now.Before(e.Expires)
}

func (s *Service) List(owner int64, request, cursor string, limit int) Listing {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := Listing{QueueInfo: QueueInfo{Pending: s.pending[owner], Limit: s.cfg.MaxPendingExportsPerUser}, Items: []Export{}}
	for _, r := range s.records {
		if r.Owner != owner || expired(r.Export, time.Now()) || request != "" && request != r.Request {
			continue
		}
		e := r.Export
		e.Outputs = nil
		result.Items = append(result.Items, e)
	}
	items := result.Items
	sort.Slice(items, func(i, j int) bool {
		if items[i].Created.Equal(items[j].Created) {
			return items[i].ID > items[j].ID
		}
		return items[i].Created.After(items[j].Created)
	})
	if cursor != "" {
		for i, item := range items {
			if item.ID == cursor {
				items = items[i+1:]
				break
			}
		}
	}
	if len(items) > limit {
		result.Next = items[limit-1].ID
		items = items[:limit]
	}
	result.Items = items
	return result
}

func (s *Service) Find(owner int64, id, action string) (Export, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if r == nil || r.Owner != owner || expired(r.Export, time.Now()) {
		return Export{}, errors.ErrNotFound
	}
	if action == "delete" {
		if r.Expires.IsZero() {
			return Export{}, errors.WithMessage(errors.ErrConflict, "请先取消任务")
		}
		return r.Export, s.remove(r)
	}
	if action == "cancel" {
		switch r.Status {
		case "queued":
			q := s.byUser[owner]
			for i, t := range q {
				if r != t {
					continue
				}
				s.byUser[owner] = append(q[:i], q[i+1:]...)
				if len(q) == 1 {
					delete(s.byUser, owner)
					for j, u := range s.order {
						if u == owner {
							s.order = append(s.order[:j], s.order[j+1:]...)
							break
						}
					}
				}
				break
			}
			s.finish(r, "cancelled", "", nil)
		case "running":
			r.cancel()
		}
	}
	return r.Export, nil
}

func (s *Service) Download(owner int64, id string, thumbnail bool) (*os.File, Output, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[s.ready[id]]
	if r != nil && r.Owner == owner && !expired(r.Export, time.Now()) {
		_, dir := s.paths(r.Export)
		for _, o := range r.Outputs {
			if o.ID == id {
				if thumbnail && (o.Width > 720 || o.Height > 1600) {
					id += ".thumb.jpg"
					o.Name = "preview.jpg"
				}
				f, err := os.Open(filepath.Join(dir, id))
				return f, o, err
			}
		}
	}
	return nil, Output{}, errors.ErrNotFound
}
