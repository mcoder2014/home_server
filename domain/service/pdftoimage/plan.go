package pdftoimage

import (
	"math"
	"regexp"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/errors"
)

type Page struct {
	Number int `json:"number"`
	Rotate int `json:"rotate"`
}
type Paper struct {
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
	Rotation int     `json:"rotation"`
}
type Size struct {
	Unit   string `json:"unit"`
	Value  int    `json:"value,omitempty"`
	Width  int    `json:"width,omitempty"`
	Height int    `json:"height,omitempty"`
}
type Options struct {
	Source     string  `json:"source_temp_file_id"`
	Request    string  `json:"client_request_id"`
	Pages      []Page  `json:"pages"`
	Mode       string  `json:"mode"`
	Size       Size    `json:"size"`
	Fit        string  `json:"fit"`
	Gap        int     `json:"gap_px"`
	Background string  `json:"background"`
	Format     string  `json:"format"`
	Quality    int     `json:"quality"`
	Segments   [][]int `json:"segments,omitempty"`
	Zip        bool    `json:"include_zip"`
}
type Tile struct {
	Page
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"width"`
	H int `json:"height"`
}
type Sheet struct {
	W     int    `json:"width"`
	H     int    `json:"height"`
	Tiles []Tile `json:"tiles"`
}
type Plan struct {
	Sheets   []Sheet `json:"sheets"`
	Segments [][]int `json:"segments"`
}

var background = regexp.MustCompile("^#[a-fA-F0-9]{6}$")
var tooLarge = errors.WithMessage(errors.ErrUnprocessable, "所选格式或分辨率无法容纳单页，请改用 PNG 或调低分辨率")

func (o Options) dimensions(papers []Paper, c config.PDFToImageConfig) ([]Tile, error) {
	if len(o.Pages) == 0 || len(o.Pages) > len(papers) || o.Gap < 0 || o.Gap > 10000 {
		return nil, errors.ErrInvalid
	}
	if o.Mode != "vertical" && o.Mode != "horizontal" && o.Mode != "separate" {
		return nil, errors.ErrInvalid
	}
	if o.Fit != "original" && !(o.Mode == "vertical" && o.Fit == "equal_width") && !(o.Mode == "horizontal" && o.Fit == "equal_height") {
		return nil, errors.ErrInvalid
	}
	if o.Format == "png" {
		if o.Quality != 0 {
			return nil, errors.ErrInvalid
		}
	} else if (o.Format != "jpeg" && o.Format != "webp") || o.Quality < 1 || o.Quality > 100 {
		return nil, errors.ErrInvalid
	}
	if o.Background != "white" && !background.MatchString(o.Background) && !(o.Format == "png" && o.Background == "transparent") {
		return nil, errors.ErrInvalid
	}
	size := o.Size
	target := size.Width
	if o.Mode == "horizontal" {
		target = size.Height
	}
	if size.Unit == "dpi" {
		if size.Value < 36 || size.Value > c.MaxDPI || size.Width != 0 || size.Height != 0 {
			return nil, errors.ErrInvalid
		}
	} else if size.Unit != "px" || target < 1 || target > c.MaxPNGEdge || size.Value != 0 || size.Width != 0 && size.Height != 0 {
		return nil, errors.ErrInvalid
	}
	tiles := make([]Tile, 0, len(o.Pages))
	seen := make(map[int]bool)
	for _, p := range o.Pages {
		if p.Number < 1 || p.Number > len(papers) || seen[p.Number] || p.Rotate < 0 || p.Rotate >= 360 || p.Rotate%90 != 0 {
			return nil, errors.ErrInvalid
		}
		seen[p.Number] = true
		doc := papers[p.Number-1]
		w, h := doc.Width, doc.Height
		if p.Rotate%180 != 0 {
			w, h = h, w
		}
		scale := float64(size.Value) / 72
		if size.Unit == "px" {
			scale = float64(target) / w
			if o.Mode == "horizontal" {
				scale = float64(target) / h
			}
		}
		if math.Max(w, h)*scale > float64(c.MaxPNGEdge)+1 {
			return nil, tooLarge
		}
		t := Tile{Page: p, W: int(math.Round(w * scale)), H: int(math.Round(h * scale))}
		if t.W < 1 || t.H < 1 {
			return nil, tooLarge
		}
		if o.Fit == "equal_width" && t.W > target {
			target = t.W
		}
		if o.Fit == "equal_height" && t.H > target {
			target = t.H
		}
		tiles = append(tiles, t)
	}
	for i := range tiles {
		t := &tiles[i]
		if o.Fit == "equal_width" {
			t.H = int(math.Round(float64(t.H) * float64(target) / float64(t.W)))
			t.W = target
		}
		if o.Fit == "equal_height" {
			t.W = int(math.Round(float64(t.W) * float64(target) / float64(t.H)))
			t.H = target
		}
	}
	return tiles, nil
}

// Layout is shared by preview and submission. Split only at page boundaries.
func Layout(o Options, papers []Paper, c config.PDFToImageConfig) (Plan, error) {
	tiles, err := o.dimensions(papers, c)
	if err != nil {
		return Plan{}, err
	}
	edge := map[string]int{"png": c.MaxPNGEdge, "jpeg": 65500, "webp": 16383}[o.Format]
	fits := func(w, h int) bool { return w <= edge && h <= edge && int64(w)*int64(h) <= c.MaxImagePixels }
	var out Plan
	var sheet Sheet
	var numbers []int
	flush := func() {
		for i := range sheet.Tiles {
			t := &sheet.Tiles[i]
			if o.Mode == "horizontal" {
				t.Y = (sheet.H - t.H) / 2
			} else {
				t.X = (sheet.W - t.W) / 2
			}
		}
		out.Sheets = append(out.Sheets, sheet)
		out.Segments = append(out.Segments, numbers)
		sheet = Sheet{}
		numbers = nil
	}
	for _, t := range tiles {
		if !fits(t.W, t.H) {
			return Plan{}, tooLarge
		}
		w, h := t.W, t.H
		if len(numbers) > 0 {
			if o.Mode == "vertical" {
				t.Y = sheet.H + o.Gap
				h += t.Y
				if sheet.W > w {
					w = sheet.W
				}
			} else {
				t.X = sheet.W + o.Gap
				w += t.X
				if sheet.H > h {
					h = sheet.H
				}
			}
			if o.Mode == "separate" || !fits(w, h) {
				flush()
				t.X, t.Y, w, h = 0, 0, t.W, t.H
			}
		}
		sheet.W, sheet.H = w, h
		sheet.Tiles = append(sheet.Tiles, t)
		numbers = append(numbers, t.Number)
	}
	flush()
	return out, nil
}
