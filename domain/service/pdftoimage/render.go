package pdftoimage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/mcoder2014/home_server/errors"
	_ "golang.org/x/image/webp"
)

type Output struct {
	ID     string `json:"temp_file_id"`
	Name   string `json:"name"`
	Bytes  int64  `json:"size_bytes"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
	Pages  []int  `json:"pages,omitempty"`
}

// Keep the page number and extension intact when a ZIP entry or download needs
// to fit a 255-byte filename. Storage paths always use the generated ID.
func outputFilename(source, suffix string) string {
	stem := strings.TrimSuffix(source, filepath.Ext(source))
	stem = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, stem)
	if strings.Trim(stem, " .") == "" {
		stem = "PDF"
	}
	for len(stem)+len(suffix) > 255 {
		_, size := utf8.DecodeLastRuneInString(stem)
		stem = stem[:len(stem)-size]
	}
	return stem + suffix
}

func canvas(ctx context.Context, file *os.File, sheet Sheet, bg string) (int, color.NRGBA, error) {
	n := 3
	fill := color.NRGBA{255, 255, 255, 255}
	if bg == "transparent" {
		return 4, color.NRGBA{}, file.Truncate(int64(sheet.W) * int64(sheet.H) * 4)
	}
	if bg != "white" {
		rgb, err := hex.DecodeString(bg[1:])
		if err != nil {
			return 0, fill, err
		}
		fill = color.NRGBA{rgb[0], rgb[1], rgb[2], 255}
	}
	if len(sheet.Tiles) == 1 {
		return n, fill, file.Truncate(int64(sheet.W) * int64(sheet.H) * 3)
	}
	buf := bytes.Repeat([]byte{fill.R, fill.G, fill.B}, 1<<18)
	for remain := sheet.W * sheet.H * n; remain > 0; remain -= len(buf) {
		if ctx.Err() != nil {
			return 0, fill, ctx.Err()
		}
		if remain < len(buf) {
			buf = buf[:remain]
		}
		if _, err := file.Write(buf); err != nil {
			return 0, fill, err
		}
	}
	return n, fill, nil
}

// Render in bounded windows at the final scale, so even a very long image is never a Go bitmap.
func (s *Service) renderPage(ctx context.Context, src string, t Tile, sheet Sheet, file *os.File, bands int, fill color.NRGBA) error {
	width, height := t.W, t.H
	if t.Rotate%180 != 0 {
		width, height = height, width
	}
	n := strconv.Itoa
	page := n(t.Number)
	const side = 3072
	for y := 0; y < height; y += side {
		for x := 0; x < width; x += side {
			rect := image.Rect(x, y, x+side, y+side).Intersect(image.Rect(0, 0, width, height))
			padded := rect.Inset(-2).Intersect(image.Rect(0, 0, width, height))
			args := []string{"-png", "-transp", "-cropbox", "-singlefile", "-f", page, "-l", page,
				"-scale-to-x", n(width), "-scale-to-y", n(height), "-x", n(padded.Min.X), "-y", n(padded.Min.Y), "-W", n(padded.Dx()), "-H", n(padded.Dy()), src, "-"}
			raw, err := s.command(ctx, filepath.Dir(file.Name()), src, "pdftocairo", nil, args...)
			if err != nil {
				return err
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(raw))
			if err != nil || cfg.Width != padded.Dx() || cfg.Height != padded.Dy() {
				return fmt.Errorf("unexpected render size %dx%d for %v", cfg.Width, cfg.Height, padded)
			}
			img, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				return err
			}
			part := image.NewNRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
			draw.Draw(part, part.Bounds(), image.NewUniform(fill), image.Point{}, draw.Src)
			draw.Draw(part, part.Bounds(), img, rect.Min.Sub(padded.Min), draw.Over)
			if err = writeWindow(ctx, file, sheet.W, bands, t, rect, part); err != nil {
				return err
			}
		}
	}
	return nil
}

// Destination coordinates are in the final, clockwise-rotated page.
func writeWindow(ctx context.Context, file *os.File, stride, bands int, t Tile, rect image.Rectangle, img *image.NRGBA) error {
	x, y, w, h := rect.Min.X, rect.Min.Y, rect.Dx(), rect.Dy()
	switch t.Rotate {
	case 90:
		x, y, w, h = t.W-rect.Max.Y, x, h, w
	case 180:
		x, y = t.W-rect.Max.X, t.H-rect.Max.Y
	case 270:
		x, y, w, h = y, t.H-rect.Max.X, h, w
	}
	row := make([]byte, w*bands)
	for r := 0; r < h; r++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for c := 0; c < w; c++ {
			sx, sy := c, r
			switch t.Rotate {
			case 90:
				sx, sy = r, w-1-c
			case 180:
				sx, sy = w-1-c, h-1-r
			case 270:
				sx, sy = h-1-r, c
			}
			at := sy*img.Stride + sx*4
			copy(row[c*bands:(c+1)*bands], img.Pix[at:at+bands])
		}
		if _, err := file.WriteAt(row, int64(((t.Y+y+r)*stride+t.X+x)*bands)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) encode(ctx context.Context, dir string, sheet Sheet, o Options, ext string, doc Document, progress func(int)) (Output, error) {
	raw := filepath.Join(dir, "image.raw")
	file, err := os.OpenFile(raw, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0600)
	if err != nil {
		return Output{}, err
	}
	defer os.Remove(raw)
	defer file.Close()
	bands, fill, err := canvas(ctx, file, sheet, o.Background)
	if err != nil {
		return Output{}, err
	}
	item := Output{ID: "tf_" + uuid.NewString(), Width: sheet.W, Height: sheet.H}
	for _, t := range sheet.Tiles {
		if err = s.renderPage(ctx, doc.Path, t, sheet, file, bands, fill); err != nil {
			return Output{}, errors.WithMessage(errors.ErrUnprocessable, fmt.Sprintf("第 %d 页渲染失败，请查看原件或调整选页", t.Number))
		}
		item.Pages = append(item.Pages, t.Number)
		progress(t.Number)
	}
	path := filepath.Join(dir, item.ID)
	opt := "[compression=4]"
	if o.Format != "png" {
		opt = fmt.Sprintf("[Q=%d,strip=true]", o.Quality)
	}
	encoded := path + "." + ext
	_, err = s.command(ctx, dir, "", "vips", nil, "rawload", raw, encoded+opt, strconv.Itoa(sheet.W), strconv.Itoa(sheet.H), strconv.Itoa(bands))
	if err != nil {
		return Output{}, errors.WithMessage(errors.ErrUnprocessable, "图片编码失败，请检查导出设置")
	}
	result, err := os.Open(encoded)
	if err != nil {
		return Output{}, err
	}
	defer result.Close()
	cfg, kind, err := image.DecodeConfig(result)
	if err != nil || kind != o.Format || cfg.Width != sheet.W || cfg.Height != sheet.H {
		return Output{}, fmt.Errorf("image verification failed for %s (%dx%d), read %s (%dx%d): %v", o.Format, sheet.W, sheet.H, kind, cfg.Width, cfg.Height, err)
	}
	stat, err := result.Stat()
	if err != nil {
		return Output{}, err
	}
	if sheet.W > 720 || sheet.H > 1600 {
		_, err = s.command(ctx, dir, "", "vips", nil, "thumbnail", encoded, path+".thumb.jpg[Q=82,strip=true]", "720", "--height", "1600", "--size", "down")
		if err != nil {
			return Output{}, errors.WithMessage(errors.ErrUnprocessable, "生成结果缩略图失败")
		}
	}
	item.Bytes = stat.Size()
	return item, os.Rename(encoded, path)
}

func archive(ctx context.Context, dir string, outputs []Output) (Output, error) {
	result := Output{ID: "tf_" + uuid.NewString()}
	f, err := os.OpenFile(filepath.Join(dir, result.ID), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return Output{}, err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	for _, o := range outputs {
		if ctx.Err() != nil {
			return Output{}, ctx.Err()
		}
		entry, err := z.CreateHeader(&zip.FileHeader{Name: o.Name, Method: zip.Store})
		if err != nil {
			return Output{}, err
		}
		src, err := os.Open(filepath.Join(dir, o.ID))
		if err != nil {
			return Output{}, err
		}
		n, err := io.Copy(entry, src)
		src.Close()
		if err != nil || n != o.Bytes {
			return Output{}, fmt.Errorf("zip entry verification failed")
		}
	}
	if err = z.Close(); err != nil {
		return Output{}, err
	}
	stat, err := f.Stat()
	if err != nil {
		return Output{}, err
	}
	result.Bytes = stat.Size()
	return result, nil
}
