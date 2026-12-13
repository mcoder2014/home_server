package webprojects

import (
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/domain/model"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func ReleaseTitle(conf *config.WebProjectsConfig, r *model.WebProjectRelease) (model.EntryTitle, error) {
	title, err := r.EntryTitle()
	if err != nil || title.Version == 1 {
		return title, err
	}
	root, err := ReleaseContentRoot(conf, r)
	if err != nil {
		return title, err
	}
	entry, err := ResolveContentPath(root, r.EntryFile)
	if err != nil {
		return title, err
	}
	return ReadEntryTitle(entry)
}

// Process only the static document head. A truncated or absent title is a valid result.
func ReadEntryTitle(path string) (model.EntryTitle, error) {
	result := model.EntryTitle{Version: 1, Reason: "missing"}
	file, err := os.Open(path)
	if err != nil {
		return result, err
	}
	defer file.Close()
	reader := &io.LimitedReader{R: file, N: 256 << 10}
	tokens := html.NewTokenizer(reader)
	inTitle := false
	var content strings.Builder
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			if tokens.Err() != io.EOF {
				return result, tokens.Err()
			}
			if reader.N == 0 {
				result.Reason = "limit"
			}
			return result, nil
		case html.StartTagToken:
			switch tokens.Token().DataAtom {
			case atom.Title:
				inTitle = true
			case atom.Html, atom.Head, atom.Meta, atom.Base, atom.Link, atom.Script, atom.Style, atom.Noscript:
			default:
				return result, nil
			}
		case html.TextToken:
			if inTitle {
				content.Write(tokens.Text())
			}
		case html.EndTagToken:
			tag := tokens.Token().DataAtom
			if tag == atom.Head {
				return result, nil
			}
			if tag != atom.Title || !inTitle {
				continue
			}
			if !utf8.ValidString(content.String()) {
				result.Reason = "encoding"
				return result, nil
			}
			chars := []rune(strings.Join(strings.Fields(content.String()), " "))
			if len(chars) > 256 {
				chars = chars[:256]
			}
			if len(chars) > 0 {
				result.Text = string(chars)
				result.Reason = ""
			}
			return result, nil
		}
	}
}
