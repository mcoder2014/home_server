// Package tempfiles owns private, account-scoped uploads. An ID is never a path supplied by a client.
package tempfiles

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/errors"
)

type Input struct {
	Key       string `json:"client_key"`
	Name      string `json:"name"`
	Size      int64  `json:"size_bytes"`
	Purpose   string `json:"purpose"`
	Retention string `json:"retention"`
	TTL       int    `json:"ttl_seconds"`
}

type File struct {
	Input
	ID      string    `json:"temp_file_id"`
	Request string    `json:"client_request_id"`
	Owner   int64     `json:"owner,string"`
	Offset  int64     `json:"offset"`
	Chunks  []string  `json:"chunks"`
	Digest  string    `json:"sha256,omitempty"`
	Expires time.Time `json:"expires_at"`
	InUse   bool      `json:"in_use"`
}
type entry struct {
	File
	refs, exports int
	writing       bool
}
type Store struct {
	Config config.TempFilesConfig
	mu     sync.Mutex
	files  map[string]*entry
}

func Open(conf config.TempFilesConfig) (*Store, error) {
	s := &Store{Config: conf, files: make(map[string]*entry)}
	owners, err := os.ReadDir(conf.StorageRoot)
	if err != nil {
		return nil, err
	}
	for _, owner := range owners {
		id, err := strconv.ParseInt(owner.Name(), 10, 64)
		if !owner.IsDir() || err != nil || id <= 0 {
			continue
		}
		root := filepath.Join(conf.StorageRoot, owner.Name())
		dirs, err := os.ReadDir(root)
		if err != nil {
			return nil, err
		}
		for _, dir := range dirs {
			if !dir.IsDir() || !strings.HasPrefix(dir.Name(), "tf_") {
				continue
			}
			path := filepath.Join(root, dir.Name())
			data, err := os.ReadFile(filepath.Join(path, "meta.json"))
			if os.IsNotExist(err) {
				if err = os.RemoveAll(path); err != nil {
					return nil, err
				}
				continue
			}
			if err != nil {
				return nil, err
			}
			e := new(entry)
			if err = json.Unmarshal(data, &e.File); err != nil || e.ID != dir.Name() || e.Owner != id {
				return nil, fmt.Errorf("invalid temporary file metadata")
			}
			if e.InUse {
				// All in-flight exports have been interrupted on restart.
				e.InUse = false
				e.Expires = time.Now().Add(time.Duration(e.TTL) * time.Second)
				if e.Retention == "after_use" {
					e.Expires = time.Now()
				}
				if err = s.save(e.File); err != nil {
					return nil, err
				}
			}
			s.files[e.ID] = e
		}
	}
	return s, nil
}

func (s *Store) Dir(f File) string {
	return filepath.Join(s.Config.StorageRoot, strconv.FormatInt(f.Owner, 10), f.ID)
}

// ContentPath keeps the extension validated by the upload endpoint. Document
// tools can require an explicit file type. Never use the client's base name.
func (s *Store) ContentPath(f File) string {
	extension := strings.ToLower(filepath.Ext(f.Name))
	return filepath.Join(s.Dir(f), "content"+extension)
}

func SaveJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", data, 0600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
func (s *Store) save(f File) error {
	return SaveJSON(filepath.Join(s.Dir(f), "meta.json"), f)
}

func (s *Store) Create(owner int64, request string, in Input) (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.files {
		if e.Owner != owner || e.Request != request || e.Key != in.Key {
			continue
		}
		if e.Input != in {
			return File{}, errors.ErrConflict
		}
		if !e.InUse && !e.Expires.After(time.Now()) {
			return File{}, errors.ErrNotFound
		}
		return e.File, nil
	}
	f := File{Input: in, Owner: owner, ID: "tf_" + uuid.NewString(), Request: request, Expires: time.Now().Add(time.Duration(s.Config.UploadTTLHours) * time.Hour)}
	if err := os.MkdirAll(s.Dir(f), 0700); err != nil {
		return File{}, err
	}
	if err := s.save(f); err != nil {
		return File{}, err
	}
	s.files[f.ID] = &entry{File: f}
	return f, nil
}

func (s *Store) lookup(owner int64, id string) *entry {
	e := s.files[id]
	if e == nil || e.Owner != owner || (!e.InUse && !e.Expires.After(time.Now())) {
		return nil
	}
	return e
}
func (s *Store) Get(owner int64, id string) (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.lookup(owner, id)
	if e == nil {
		return File{}, errors.ErrNotFound
	}
	return e.File, nil
}

// Pin holds the original through a preview or a complete export, including time in the queue.
func (s *Store) Pin(owner int64, id, purpose string, export bool) (File, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.lookup(owner, id)
	if e == nil || e.Purpose != purpose {
		return File{}, errors.ErrNotFound
	}
	if e.Digest == "" {
		return File{}, errors.WithMessage(errors.ErrConflict, "文件还没有上传完成")
	}
	if export {
		if !e.InUse {
			f := e.File
			f.InUse = true
			if err := s.save(f); err != nil {
				return File{}, err
			}
			e.File = f
		}
		e.exports++
	}
	e.refs++
	return e.File, nil
}

func (s *Store) Release(id string, export, used bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.files[id]
	e.refs--
	if !export {
		if e.refs == 0 && !e.writing && !e.Expires.After(time.Now()) {
			return s.remove(e)
		}
		return nil
	}
	e.exports--
	if e.exports > 0 {
		return nil
	}
	e.InUse = false
	if used {
		e.Expires = time.Now().Add(time.Duration(e.TTL) * time.Second)
		if e.Retention == "after_use" {
			e.Expires = time.Now()
		}
	}
	if e.refs == 0 && !e.Expires.After(time.Now()) {
		return s.remove(e)
	}
	return s.save(e.File)
}

func (s *Store) remove(e *entry) error {
	if err := os.RemoveAll(s.Dir(e.File)); err != nil {
		return err
	}
	delete(s.files, e.ID)
	return nil
}
func (s *Store) Delete(owner int64, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.lookup(owner, id)
	if e == nil {
		return errors.ErrNotFound
	}
	if e.refs > 0 || e.writing {
		return errors.WithMessage(errors.ErrConflict, "仍在使用中，请先取消对应任务")
	}
	return s.remove(e)
}
func (s *Store) Clean(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.files {
		if !e.writing && e.refs == 0 && !e.Expires.After(now) {
			if err := s.remove(e); err != nil {
				return err
			}
		}
	}
	return nil
}

// Append verifies an entire chunk before committing its offset. Interrupted writes can be overwritten.
func (s *Store) Append(owner int64, id, contentRange, digest, final string, body io.Reader, verify func() error) (File, error) {
	s.mu.Lock()
	e := s.lookup(owner, id)
	if e == nil {
		s.mu.Unlock()
		return File{}, errors.ErrNotFound
	}
	if e.writing {
		s.mu.Unlock()
		return File{}, errors.ErrConflict
	}
	e.writing = true
	f := e.File
	s.mu.Unlock()
	defer func() { s.mu.Lock(); e.writing = false; s.mu.Unlock() }()
	var start, end, total int64
	if _, err := fmt.Sscanf(contentRange, "bytes %d-%d/%d", &start, &end, &total); err != nil || fmt.Sprintf("bytes %d-%d/%d", start, end, total) != contentRange || start < 0 || total != f.Size || end < start || end >= total || start%s.Config.ChunkBytes != 0 ||
		(end+1 != total && end-start+1 != s.Config.ChunkBytes) || end-start+1 > s.Config.ChunkBytes {
		return File{}, errors.ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(body, end-start+2))
	if err != nil || int64(len(data)) != end-start+1 || fmt.Sprintf("%x", sha256.Sum256(data)) != digest {
		return File{}, errors.WithMessage(errors.ErrUnprocessable, "分片校验失败，请重新选择原文件")
	}
	if start < f.Offset && start/s.Config.ChunkBytes < int64(len(f.Chunks)) && f.Chunks[start/s.Config.ChunkBytes] == digest && (end+1 != total || final == f.Digest) {
		return f, nil
	}
	if start != f.Offset || f.Digest != "" {
		return File{}, errors.ErrConflict
	}
	file, err := os.OpenFile(s.ContentPath(f), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return File{}, err
	}
	defer file.Close()
	if _, err = file.WriteAt(data, start); err != nil {
		return File{}, err
	}
	f.Offset = end + 1
	f.Chunks = append(f.Chunks, digest)
	if f.Offset == total {
		h := sha256.New()
		if _, err = io.Copy(h, file); err != nil {
			return File{}, err
		}
		f.Digest = hex.EncodeToString(h.Sum(nil))
		if f.Digest != final {
			return File{}, errors.WithMessage(errors.ErrUnprocessable, "完整文件校验失败")
		}
		f.Expires = time.Now().Add(time.Duration(f.TTL) * time.Second)
	}
	if err = verify(); err != nil {
		return File{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lookup(owner, id) == nil {
		return File{}, errors.ErrNotFound
	}
	if err = s.save(f); err != nil {
		return File{}, err
	}
	e.File = f
	return f, nil
}
