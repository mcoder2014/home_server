package webprojects

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mcoder2014/home_server/domain/model"
)

func TestStaticEntryTitle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "entry.html")
	for content, want := range map[string]string{
		"<head><title> 雪山  &amp; \n 金田 </title></head>":                           "雪山 & 金田",
		"<script>document.title='Ignored'</script><body><title>no</title>":        "",
		"<!-- <title>ignore</title> --><TITLE>First</TITLE><title>Second</title>": "First",
		"<title>" + strings.Repeat("字", 300) + "</title>":                         strings.Repeat("字", 256),
		strings.Repeat(" ", 256<<10) + "<title>late</title>":                      "",
	} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		title, err := ReadEntryTitle(path)
		if err != nil || title.Version != 1 || title.Text != want {
			t.Fatal(title, err)
		}
	}
	r := model.WebProjectRelease{Extra: `{"unknown":[1],"error_message":"saved"}`}
	if err := r.SetEntryTitle(model.EntryTitle{Version: 1, Text: "雪山"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Extra, `"unknown":[1]`) || r.DecodeExtra() != nil || r.ErrorMessage != "saved" {
		t.Fatal(r.Extra)
	}
}
