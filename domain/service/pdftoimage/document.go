package pdftoimage

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mcoder2014/home_server/domain/service/tempfiles"
	"github.com/mcoder2014/home_server/errors"
)

const purpose = "pdf_to_image"

type Document struct {
	Path   string  `json:"-"`
	Papers []Paper `json:"pages"`
	Count  int     `json:"page_count"`
}

func (s *Service) tool(name string) string {
	if s.cfg.ToolsRoot != "" && (name == "vips" || name == "qpdf") {
		return filepath.Join(s.cfg.ToolsRoot, "usr/bin", name)
	}
	return filepath.Join("/usr/bin", name)
}

type commandBuffer struct {
	data  bytes.Buffer
	limit int
}

func (b *commandBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.data.Len() {
		return 0, fmt.Errorf("PDF tool output exceeds limit")
	}
	return b.data.Write(p)
}

// A private environment prevents tools inheriting server credentials. Passwords are delivered via stdin.
func (s *Service) command(ctx context.Context, dir, source, name string, input io.Reader, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(s.cfg.StallTimeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/prlimit", append([]string{"--core=0", "--nofile=512", "--as=8589934592", "--", s.cfg.SandboxPath, source, s.tool(name)}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "TMPDIR=" + dir, "VIPS_CONCURRENCY=2", "VIPS_WARNING=0"}
	if s.cfg.ToolsRoot != "" {
		cmd.Env = append(cmd.Env, "LD_LIBRARY_PATH="+filepath.Join(s.cfg.ToolsRoot, "usr/lib/x86_64-linux-gnu"))
	}
	cmd.Stdin = input
	// Never expose parser output, which may contain document metadata or credentials.
	stdout := commandBuffer{limit: 64 << 20}
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		if ctx.Err() == nil {
			log.Printf("pdf_to_image %s exited with code %d", name, cmd.ProcessState.ExitCode())
		}
		return nil, err
	}
	return stdout.data.Bytes(), nil
}

var pageCount = regexp.MustCompile(`(?m)^Pages:\s+(\d+)\s*$`)
var boxLine = regexp.MustCompile(`(?m)^Page +([0-9]+) (rot|CropBox):[ \t]*(.*)$`)
var damaged = errors.WithMessage(errors.ErrUnprocessable, "无法读取 PDF 页面，请检查文件是否完整")
var locked = errors.WithMessage(errors.ErrUnprocessable, "需要正确的 PDF 打开密码")

func parsePapers(info []byte, max int) ([]Paper, error) {
	counts := pageCount.FindAllSubmatch(info, -1)
	if len(counts) == 0 {
		return nil, damaged
	}
	n, err := strconv.Atoi(string(counts[len(counts)-1][1]))
	if err != nil || n <= 0 {
		return nil, damaged
	}
	if n > max {
		return nil, errors.WithMessage(errors.ErrTooLarge, "PDF 页数超过上限")
	}
	papers := make([]Paper, n)
	for _, line := range boxLine.FindAllSubmatch(info, -1) {
		page, err := strconv.Atoi(string(line[1]))
		if err != nil || page < 1 || page > n {
			return nil, damaged
		}
		p := &papers[page-1]
		if string(line[2]) == "rot" {
			p.Rotation, err = strconv.Atoi(strings.TrimSpace(string(line[3])))
			if err != nil || p.Rotation%90 != 0 {
				return nil, damaged
			}
			continue
		}
		var x0, y0, x1, y1 float64
		if _, err = fmt.Sscan(string(line[3]), &x0, &y0, &x1, &y1); err != nil {
			return nil, damaged
		}
		p.Width, p.Height = x1-x0, y1-y0
	}
	for i, p := range papers {
		if !(p.Width > 0 && p.Height > 0 && p.Width <= 1e8 && p.Height <= 1e8) {
			return nil, damaged
		}
		if p.Rotation%180 != 0 {
			papers[i].Width, papers[i].Height = p.Height, p.Width
		}
	}
	return papers, nil
}

func linePresent(data []byte, line string) bool {
	for _, v := range bytes.Split(data, []byte{'\n'}) {
		if string(v) == line {
			return true
		}
	}
	return false
}

// inspect reads only a sealed, pinned original. The cache and unlocked copy expire with it.
func (s *Service) inspect(ctx context.Context, f tempfiles.File, password string) (Document, error) {
	src := filepath.Join(s.Files.Dir(f), "content")
	dir := filepath.Join(s.Files.Dir(f), "preview")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return Document{}, err
	}
	file, err := os.Open(src)
	if err != nil {
		return Document{}, err
	}
	header := make([]byte, 1024)
	n, err := file.Read(header)
	file.Close()
	if err != nil || !bytes.Contains(header[:n], []byte("%PDF-")) {
		return Document{}, damaged
	}
	if len(password) > 1024 || strings.ContainsAny(password, "\x00\r\n") {
		return Document{}, locked
	}
	security, err := s.command(ctx, dir, src, "qpdf", strings.NewReader(password+"\n"), "--password-file=-", "--show-encryption", src)
	if linePresent(security, "Incorrect password supplied") {
		return Document{}, locked
	}
	if err != nil {
		return Document{}, damaged
	}
	if !linePresent(security, "File is not encrypted") {
		if !linePresent(security, "extract for any purpose: allowed") {
			return Document{}, errors.WithMessage(errors.ErrForbidden, "文档禁止提取内容")
		}
		dst := filepath.Join(dir, "unlocked.pdf")
		tmp := dst + "." + uuid.NewString()
		defer os.Remove(tmp)
		if _, err = s.command(ctx, dir, src, "qpdf", strings.NewReader(password+"\n"), "--password-file=-", "--decrypt", src, tmp); err != nil {
			return Document{}, locked
		}
		if err = os.Rename(tmp, dst); err != nil {
			return Document{}, err
		}
		src = dst
	}
	info, err := s.command(ctx, dir, src, "pdfinfo", nil, "-f", "1", "-l", strconv.Itoa(s.cfg.MaxPages+1), "-box", src)
	if err != nil {
		return Document{}, damaged
	}
	pages, err := parsePapers(info, s.cfg.MaxPages)
	if err != nil {
		return Document{}, err
	}
	return Document{Path: src, Papers: pages, Count: len(pages)}, nil
}

func (s *Service) releasePreview(id string) {
	if err := s.Files.Release(id, false, false); err != nil {
		log.Printf("pdf_to_image release preview: %T", err)
	}
}

func (s *Service) Inspect(ctx context.Context, owner int64, id, password string) (Document, error) {
	f, err := s.Files.Pin(owner, id, purpose, false)
	if err != nil {
		return Document{}, err
	}
	defer s.releasePreview(id)
	if d, ok := s.docs.Load(id); ok {
		return d.(Document), nil
	}
	select {
	case s.preview <- struct{}{}:
		defer func() { <-s.preview }()
	case <-ctx.Done():
		return Document{}, ctx.Err()
	}
	if d, ok := s.docs.Load(id); ok {
		return d.(Document), nil
	}
	d, err := s.inspect(ctx, f, password)
	if err == nil {
		s.docs.Store(id, d)
	}
	return d, err
}

func (s *Service) Thumbnail(ctx context.Context, owner int64, id string, page int) (*os.File, error) {
	f, err := s.Files.Pin(owner, id, purpose, false)
	if err != nil {
		return nil, err
	}
	defer s.releasePreview(id)
	d, err := s.Inspect(ctx, owner, id, "")
	if err != nil {
		return nil, err
	}
	if page < 1 || page > d.Count {
		return nil, errors.ErrInvalid
	}
	select {
	case s.preview <- struct{}{}:
		defer func() { <-s.preview }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	dir := filepath.Join(s.Files.Dir(f), "preview")
	path := filepath.Join(dir, fmt.Sprintf("thumb-%d", page))
	if _, err = os.Stat(path + ".jpg"); os.IsNotExist(err) {
		num := strconv.Itoa(page)
		tmp := path + "." + uuid.NewString()
		defer os.Remove(tmp + ".jpg")
		_, err = s.command(ctx, dir, d.Path, "pdftocairo", nil, "-cropbox", "-singlefile", "-f", num, "-l", num, "-scale-to", "480", "-jpeg", d.Path, tmp)
		if err != nil {
			return nil, damaged
		}
		if err = os.Rename(tmp+".jpg", path+".jpg"); err != nil {
			return nil, err
		}
	}
	return os.Open(path + ".jpg")
}
