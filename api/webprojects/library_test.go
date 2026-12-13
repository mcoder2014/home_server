package webprojects

import (
	"net/url"
	"strings"
	"testing"
)

func TestParseLibrary(t *testing.T) {
	for _, raw := range []string{"scope=trash&status=enabled", "scope=folder", "scope=unfiled&q=a", "limit=101", "folder_id=0", "sort=name", "status=deleted", "q=" + strings.Repeat("雪", 301)} {
		values, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := parseLibrary(values); err == nil {
			t.Fatal(raw)
		}
	}
	q, err := parseLibrary(url.Values{"q": {"https://example.com/p/Atlas/index.html?x=123#top"}})
	if err != nil || q.Query != "/p/atlas" || q.Limit != 20 || q.Sort != "updated_desc" || q.Scope != "all" {
		t.Fatal(q, err)
	}
}
