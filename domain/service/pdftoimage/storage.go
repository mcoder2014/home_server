package pdftoimage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mcoder2014/home_server/domain/service/tempfiles"
)

func (s *Service) restore() error {
	owners, err := os.ReadDir(s.cfg.WorkRoot)
	if err != nil {
		return err
	}
	for _, owner := range owners {
		uid, err := strconv.ParseInt(owner.Name(), 10, 64)
		if err != nil || uid <= 0 || !owner.IsDir() {
			continue
		}
		parent := filepath.Join(s.cfg.WorkRoot, owner.Name(), "exports")
		entries, err := os.ReadDir(parent)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, e := range entries {
			if !e.IsDir() || !strings.HasPrefix(e.Name(), "p2i_") {
				continue
			}
			path := filepath.Join(parent, e.Name(), "pdf_to_image_export.json")
			data, err := os.ReadFile(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			var r record
			if err = json.Unmarshal(data, &r); err != nil || r.Owner != uid || r.ID != e.Name() {
				return fmt.Errorf("invalid PDF export manifest")
			}
			if r.Expires.IsZero() {
				r.Status = "interrupted"
				r.Message = "服务重启，导出已中断"
				r.Expires = time.Now().Add(time.Duration(s.cfg.ResultTTLSeconds) * time.Second)
				dir, dst := s.paths(r.Export)
				if err = os.RemoveAll(filepath.Join(dir, "work")); err != nil {
					return err
				}
				if err = os.RemoveAll(dst); err != nil {
					return err
				}
				if err = tempfiles.SaveJSON(path, &r); err != nil {
					return err
				}
			}
			s.records[r.ID] = &r
			if r.Status == "completed" {
				for _, out := range r.Outputs {
					s.ready[out.ID] = r.ID
				}
			}
		}
	}
	return s.Clean(time.Now())
}

func (s *Service) remove(r *record) error {
	dir, dst := s.paths(r.Export)
	for _, o := range r.Outputs {
		delete(s.ready, o.ID)
	}
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	delete(s.records, r.ID)
	return nil
}
func (s *Service) Clean(now time.Time) error {
	if err := s.Files.Clean(now); err != nil {
		return err
	}
	s.docs.Range(func(k, v any) bool {
		if _, err := os.Stat(v.(Document).Path); os.IsNotExist(err) {
			s.docs.Delete(k)
		}
		return true
	})
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.records {
		if expired(r.Export, now) {
			if err := s.remove(r); err != nil {
				return err
			}
		}
	}
	return nil
}
