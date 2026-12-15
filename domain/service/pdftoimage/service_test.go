package pdftoimage

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/service/tempfiles"
	"github.com/mcoder2014/home_server/errors"
	"github.com/stretchr/testify/require"
)

func settings() config.PDFToImageConfig {
	return config.PDFToImageConfig{MaxFileBytes: 2 << 30, MaxPages: 10000, MaxDPI: 1200, MaxImagePixels: 1e9, MaxPNGEdge: 500000, PreviewWorkers: 1, RenderWorkers: 2, MaxPendingExportsPerUser: 1000, ResultTTLSeconds: 86400, StallTimeoutSeconds: 90}
}

func TestLayout(t *testing.T) {
	p := Paper{Width: 210 * 72 / 25.4, Height: 297 * 72 / 25.4}
	papers := make([]Paper, 20)
	o := Options{Mode: "vertical", Fit: "equal_width", Background: "white", Format: "png", Size: Size{Unit: "dpi", Value: 300}}
	for i := range papers {
		papers[i] = p
		o.Pages = append(o.Pages, Page{Number: i + 1})
	}
	plan, err := Layout(o, papers, settings())
	require.NoError(t, err)
	require.Equal(t, 2480, plan.Sheets[0].W)
	require.Equal(t, 70160, plan.Sheets[0].H)
	o.Format = "jpeg"
	o.Quality = 92
	plan, err = Layout(o, papers, settings())
	require.NoError(t, err)
	require.Len(t, plan.Segments, 2)
	require.Len(t, plan.Segments[0], 18)
	o.Format = "webp"
	plan, err = Layout(o, papers, settings())
	require.NoError(t, err)
	require.Len(t, plan.Segments, 5)
	o.Mode = "horizontal"
	o.Fit = "equal_height"
	o.Gap = 16
	o.Pages = []Page{{Number: 5}, {Number: 2, Rotate: 90}}
	o.Size = Size{Unit: "px", Height: 2400}
	plan, err = Layout(o, papers, settings())
	require.NoError(t, err)
	require.Equal(t, 2400, plan.Sheets[0].H)
	require.Equal(t, plan.Sheets[0].Tiles[0].W+16, plan.Sheets[0].Tiles[1].X)
	o.Pages[0].Number = 2
	_, err = Layout(o, papers, settings())
	require.Error(t, err)
	o.Pages[0].Number = 21
	_, err = Layout(o, papers, settings())
	require.Error(t, err)
}

func fixture() []byte {
	stream := "1 0 0 rg 0 0 100 120 re f\n"
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 300] /Resources << >> /Contents 5 0 R >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 250 400] /CropBox [10 10 210 360] /Rotate 90 /Resources << >> /Contents 5 0 R >>", fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)}
	return testPDF(objects)
}

func testPDF(objects []string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	var offsets []int
	for i, obj := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	start := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, start)
	return b.Bytes()
}

func upload(t *testing.T, s *Service, body []byte, retention string) string {
	t.Helper()
	f, err := s.Files.Create(1, "request"+strconv.Itoa(len(body)), tempfiles.Input{Key: "a", Purpose: purpose, Name: "中文.pdf", Retention: retention, TTL: 7200, Size: int64(len(body))})
	require.NoError(t, err)
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	_, err = s.Files.Append(1, f.ID, fmt.Sprintf("bytes 0-%d/%d", len(body)-1, len(body)), digest, digest, bytes.NewReader(body), func() error { return nil })
	require.NoError(t, err)
	return f.ID
}

func newService(t *testing.T) *Service {
	t.Helper()
	c := settings()
	c.WorkRoot = t.TempDir()
	c.PreviewWorkers = 3
	c.SandboxPath = os.Getenv("HS_PDF_SANDBOX")
	if c.SandboxPath == "" {
		t.Skip("set HS_PDF_SANDBOX to the compiled pdf-render-sandbox")
	}
	c.ToolsRoot = os.Getenv("HS_PDF_TOOLS")
	files, err := tempfiles.Open(config.TempFilesConfig{StorageRoot: t.TempDir(), ChunkBytes: 16 << 20, UploadTTLHours: 24})
	require.NoError(t, err)
	if c.ToolsRoot == "" {
		if _, err = os.Stat("/usr/bin/vips"); err != nil {
			t.Skip("requires Poppler, libvips and qpdf")
		}
	}
	s, err := New(c, files, func(owner int64) bool { return owner == 1 })
	require.NoError(t, err)
	return s
}

func TestQueueAtomicLimitAndRestart(t *testing.T) {
	s := newService(t)
	id := upload(t, s, fixture(), "after_use")
	o := Options{Source: id, Mode: "separate", Fit: "original", Format: "png", Background: "white", Size: Size{Unit: "dpi", Value: 96}, Pages: []Page{{Number: 1}}}
	ctx := context.Background()
	first, err := s.Inspect(ctx, 1, id, "")
	require.NoError(t, err)
	require.Equal(t, 2, first.Count)
	_, err = s.Inspect(ctx, 2, id, "")
	require.ErrorIs(t, err, errors.ErrNotFound)
	var saved Export
	for i := 0; i < 999; i++ {
		o.Request = strconv.Itoa(i)
		saved, err = s.Submit(ctx, 1, o)
		require.NoError(t, err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for i := 0; i < 12; i++ {
		v := o
		v.Request = "other" + strconv.Itoa(i)
		wg.Add(1)
		go func() { defer wg.Done(); _, err := s.Submit(ctx, 1, v); errs <- err }()
	}
	wg.Wait()
	close(errs)
	count := 0
	for err := range errs {
		if err == nil {
			count++
		} else {
			require.ErrorIs(t, err, errors.ErrRateLimited)
		}
	}
	require.Equal(t, 1, count)
	require.Equal(t, 1000, s.List(1, "", "", 5).Pending)
	require.Zero(t, s.List(2, "", "", 5).Pending)
	duplicate, err := s.Submit(ctx, 1, o)
	require.NoError(t, err)
	require.Equal(t, saved.ID, duplicate.ID)
	_, err = s.Find(2, saved.ID, "cancel")
	require.ErrorIs(t, err, errors.ErrNotFound)
	r, run := s.take()
	require.Equal(t, 1000, s.List(1, "", "", 1).Pending)
	_, err = s.Find(1, r.ID, "cancel")
	require.NoError(t, err)
	require.ErrorIs(t, run.Err(), context.Canceled)
	require.Equal(t, 1000, s.List(1, "", "", 1).Pending)
	s.finish(r, "cancelled", "", nil)
	require.Equal(t, 999, s.List(1, "", "", 1).Pending)
	o.Request = "after"
	_, err = s.Submit(ctx, 1, o)
	require.NoError(t, err)
	_, err = s.Find(1, saved.ID, "cancel")
	require.NoError(t, err)
	require.Equal(t, 999, s.List(1, "", "", 1).Pending)
	require.ErrorIs(t, s.Files.Delete(1, id), errors.ErrConflict)
	files, err := tempfiles.Open(s.Files.Config)
	require.NoError(t, err)
	recovered, err := New(s.cfg, files, s.active)
	require.NoError(t, err)
	require.Zero(t, recovered.List(1, "", "", 1).Pending)
	_, err = files.Get(1, id)
	require.ErrorIs(t, err, errors.ErrNotFound)
}

func TestOutputFilename(t *testing.T) {
	require.Equal(t, "年报 v2.1-7.jpg", outputFilename("年报 v2.1.PdF", "-7.jpg"))
	require.Equal(t, "a_b_c_.png", outputFilename("a:b?c\t.pdf", ".png"))
	require.Equal(t, "PDF.zip", outputFilename(".pdf", ".zip"))
	require.Equal(t, strings.Repeat("中", 82)+"-12.webp", outputFilename(strings.Repeat("中", 100)+".pdf", "-12.webp"))
}

func TestRenderAndRecover(t *testing.T) {
	s := newService(t)
	id := upload(t, s, fixture(), "ttl")
	ctx := context.Background()
	d, err := s.Inspect(ctx, 1, id, "")
	require.NoError(t, err)
	require.Equal(t, 350., d.Papers[1].Width)
	require.Equal(t, 200., d.Papers[1].Height)
	checks := make(chan error, 3)
	for i := 0; i < 3; i++ {
		go func() {
			thumb, e := s.Thumbnail(ctx, 1, id, 1)
			if e == nil {
				_, _, e = image.Decode(thumb)
				thumb.Close()
			}
			checks <- e
		}()
	}
	for i := 0; i < 3; i++ {
		require.NoError(t, <-checks)
	}
	for _, format := range []string{"png", "jpeg", "webp"} {
		ext := format
		if format == "jpeg" {
			ext = "jpg"
		}
		for _, mode := range []string{"vertical", "horizontal", "separate"} {
			t.Log(format, mode)
			o := Options{Source: id, Request: mode + format, Mode: mode, Fit: "original", Gap: 12, Background: "white", Format: format, Quality: 92, Pages: []Page{{2, 0}, {1, 90}}, Zip: true, Size: Size{Unit: "dpi", Value: 72}}
			if format == "png" {
				o.Quality = 0
				o.Background = "transparent"
			}
			_, p, err := s.Preview(ctx, 1, o)
			require.NoError(t, err)
			o.Segments = p.Segments
			e, err := s.Submit(ctx, 1, o)
			require.NoError(t, err)
			r, run := s.take()
			result, err := s.run(run, r)
			require.NoError(t, err)
			r.cancel()
			s.finish(r, "completed", "", result)
			require.Equal(t, "completed", r.Status)
			require.Zero(t, s.List(1, "", "", 2).Pending)
			_, _, err = s.Download(2, result[0].ID, false)
			require.ErrorIs(t, err, errors.ErrNotFound)
			f, out, err := s.Download(1, result[0].ID, false)
			require.NoError(t, err)
			im, kind, err := image.Decode(f)
			f.Close()
			require.NoError(t, err)
			require.Equal(t, format, kind)
			red, green, _, alpha := im.At(40, 40).RGBA()
			require.Greater(t, red, uint32(50000))
			require.Less(t, green, uint32(10000))
			require.Greater(t, alpha, uint32(50000))
			if format == "png" {
				_, _, _, a := im.At(290, 150).RGBA()
				require.Zero(t, a)
			}
			if mode != "separate" {
				require.Equal(t, "中文."+ext, out.Name)
			}
			switch mode {
			case "vertical":
				require.Equal(t, 412, out.Height)
			case "horizontal":
				require.Equal(t, 662, out.Width)
			case "separate":
				require.Len(t, result, 3)
				require.Equal(t, "中文-2."+ext, out.Name)
				require.Equal(t, "中文-1."+ext, result[1].Name)
				z, item, err := s.Download(1, result[2].ID, false)
				require.NoError(t, err)
				require.Equal(t, "中文.zip", item.Name)
				reader, err := zip.NewReader(z, item.Bytes)
				require.NoError(t, err)
				require.Len(t, reader.File, 2)
				require.Equal(t, out.Name, reader.File[0].Name)
				require.Equal(t, result[1].Name, reader.File[1].Name)
				z.Close()
			}
			restored, err := New(s.cfg, s.Files, s.active)
			require.NoError(t, err)
			again, err := restored.Find(1, e.ID, "get")
			require.NoError(t, err)
			require.Equal(t, "completed", again.Status)
			require.Equal(t, result, again.Outputs)
			_, err = s.Find(1, e.ID, "delete")
			require.NoError(t, err)
			_, _, err = s.Download(1, out.ID, false)
			require.Error(t, err)
		}
	}
	require.NoError(t, s.Clean(time.Now().Add(25*time.Hour)))
	_, err = s.Files.Get(1, id)
	require.Error(t, err)
}

func TestProtectedAndDamaged(t *testing.T) {
	s := newService(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "x.pdf")
	require.NoError(t, os.WriteFile(input, fixture(), 0600))
	cmd := exec.Command(s.tool("qpdf"), "--encrypt", "fixture", "owner", "256", "--", input, "-")
	data, err := cmd.Output()
	require.NoError(t, err)
	id := upload(t, s, data, "ttl")
	_, err = s.Inspect(context.Background(), 1, id, "wrong")
	require.ErrorIs(t, err, locked)
	_, err = s.Inspect(context.Background(), 1, id, "fixture")
	require.NoError(t, err)
	id = upload(t, s, []byte("not a PDF"), "ttl")
	_, err = s.Inspect(context.Background(), 1, id, "")
	require.ErrorIs(t, err, damaged)
}
func TestLargeRotatedPageAndThumbnail(t *testing.T) {
	s := newService(t)
	id := upload(t, s, fixture(), "ttl")
	ctx := context.Background()
	o := Options{Source: id, Request: "print", Mode: "separate", Fit: "original", Format: "png", Background: "transparent", Size: Size{Unit: "dpi", Value: 792}, Pages: []Page{{1, 270}}}
	_, err := s.Submit(ctx, 1, o)
	require.NoError(t, err)
	r, run := s.take()
	result, err := s.run(run, r)
	require.NoError(t, err)
	r.cancel()
	s.finish(r, "completed", "", result)
	require.Equal(t, "中文.png", result[0].Name)
	f, _, err := s.Download(1, result[0].ID, false)
	require.NoError(t, err)
	im, _, err := image.Decode(f)
	f.Close()
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 3300, 2200), im.Bounds())
	for _, x := range []int{3071, 3072, 3073, 3299} {
		red, green, _, a := im.At(x, 1500).RGBA()
		require.Greater(t, red, uint32(60000))
		require.Zero(t, green)
		require.NotZero(t, a)
	}
	_, _, _, alpha := im.At(0, 0).RGBA()
	require.Zero(t, alpha)
	f, _, err = s.Download(1, result[0].ID, true)
	require.NoError(t, err)
	defer f.Close()
	small, kind, err := image.DecodeConfig(f)
	require.NoError(t, err)
	require.Equal(t, "jpeg", kind)
	require.Equal(t, 720, small.Width)
	require.Equal(t, 480, small.Height)
}

// Optional acceptance test: encode 20 full A4 pages without allocating a 174 MP Go image.
func TestLongPNG(t *testing.T) {
	if os.Getenv("HS_PDF_LONG_TEST") != "1" {
		t.Skip("set HS_PDF_LONG_TEST=1 to render the 20-page acceptance sample")
	}
	s := newService(t)
	dir := t.TempDir()
	input := filepath.Join(dir, "a4.pdf")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595.28 841.89] /Resources << >> /Contents 4 0 R >>"}
	stream := "0 0.5 0.2 rg 0 0 590 840 re f\n"
	objects = append(objects, fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream))
	require.NoError(t, os.WriteFile(input, testPDF(objects), 0600))
	args := []string{"--empty", "--pages"}
	o := Options{Request: "a4", Mode: "vertical", Fit: "equal_width", Format: "png", Background: "white", Size: Size{Unit: "dpi", Value: 300}}
	for i := 1; i <= 20; i++ {
		args = append(args, input, "1")
		o.Pages = append(o.Pages, Page{Number: i})
	}
	raw, err := exec.Command(s.tool("qpdf"), append(args, "--", "-")...).Output()
	require.NoError(t, err)
	o.Source = upload(t, s, raw, "after_use")
	ctx := context.Background()
	_, plan, err := s.Preview(ctx, 1, o)
	require.NoError(t, err)
	require.Len(t, plan.Sheets, 1)
	o.Segments = plan.Segments
	_, err = s.Submit(ctx, 1, o)
	require.NoError(t, err)
	r, run := s.take()
	out, err := s.run(run, r)
	require.NoError(t, err)
	r.cancel()
	s.finish(r, "completed", "", out)
	require.Len(t, out, 1)
	require.Equal(t, 2480, out[0].Width)
	require.Equal(t, 70160, out[0].Height)
	t.Logf("actual %dx%d, %d bytes", out[0].Width, out[0].Height, out[0].Bytes)
}

// Use only generated test input for tool diagnostics. Production suppresses all parser output.
func TestRendererSandbox(t *testing.T) {
	s := newService(t)
	id := upload(t, s, fixture(), "ttl")
	source, err := s.Files.Get(1, id)
	require.NoError(t, err)
	dir := filepath.Join(s.Files.Dir(source), "preview")
	require.NoError(t, os.MkdirAll(dir, 0700))
	input := s.Files.ContentPath(source)
	require.Equal(t, "content.pdf", filepath.Base(input))
	other := filepath.Join(t.TempDir(), "private.pdf")
	require.NoError(t, os.WriteFile(other, fixture(), 0600))
	env := []string{"LC_ALL=C", "PATH=/usr/bin:/bin", "TMPDIR=" + dir, "VIPS_CONCURRENCY=2", "VIPS_WARNING=0"}
	if s.cfg.ToolsRoot != "" {
		env = append(env, "LD_LIBRARY_PATH="+filepath.Join(s.cfg.ToolsRoot, "usr/lib/x86_64-linux-gnu"))
	}
	for _, step := range []struct {
		name string
		args []string
	}{
		{"qpdf", []string{"--password-file=-", "--show-encryption", input}},
		{"pdfinfo", []string{"-f", "1", "-l", "10001", "-box", input}},
		{"pdftocairo", []string{"-cropbox", "-singlefile", "-f", "1", "-l", "1", "-scale-to", "480", "-jpeg", input, "thumb"}},
		{"vips", []string{"thumbnail", "thumb.jpg", "small.jpg", "100"}},
	} {
		cmd := exec.Command("/usr/bin/prlimit", append([]string{"--core=0", "--nofile=512", "--as=8589934592", "--", s.cfg.SandboxPath, input, s.tool(step.name)}, step.args...)...)
		cmd.Dir = dir
		cmd.Env = env
		if step.name == "qpdf" {
			cmd.Stdin = bytes.NewReader([]byte{10})
		}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		log, err := cmd.Output()
		t.Logf("%s: %s, stderr: %s", step.name, log, stderr.Bytes())
		require.NoError(t, err, step.name)
		if step.name == "pdfinfo" {
			pages, err := parsePapers(log, s.cfg.MaxPages)
			require.NoError(t, err)
			require.Len(t, pages, 2)
		}
	}
	_, err = s.Inspect(context.Background(), 1, id, "")
	require.NoError(t, err)
	_, err = s.command(context.Background(), dir, input, "pdfinfo", nil, other)
	require.Error(t, err, "the parser must not read a sibling account's input")
}
