package webprojects

import (
	"reflect"
	"testing"
	"time"

	"github.com/mcoder2014/home_server/domain/model"
)

func TestTokensAndConfirmedMatches(t *testing.T) {
	terms := projectTerms("雪山%", "atlas-site", "Cafe\u0301😀")
	for _, q := range []string{"雪", "山%", "/p/atlas", "😀", "é😀"} {
		if !terms[searchToken(q)] {
			t.Fatal(q)
		}
	}
	if terms["%c"] || len(matchFields("雪%", "雪山%", "", "atlas")) != 0 {
		t.Fatal("false positive")
	}
	if !reflect.DeepEqual(matchFields("atlas", "ATLAS", "Atlas Guide", "atlas-site"), []string{"name", "title", "url"}) {
		t.Fatal("missing matches")
	}
}

func TestCandidatePages(t *testing.T) {
	var rows []libraryRow
	for i := 0; i < 403; i++ {
		name := "atlas"
		if i < 200 {
			name = "atomic"
		}
		rows = append(rows, libraryRow{WebProject: model.WebProject{ID: int64(i + 1), Name: name, UpdateTime: time.Unix(52, 123456000)}})
	}
	q := LibraryQuery{Query: "atlas", Limit: 100}
	key, err := decodeKey("", "owner/1")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		start, want, last int
		reason            string
	}{{0, 0, 200, "scan"}, {200, 100, 300, "matches"}, {300, 100, 400, "matches"}, {400, 3, 0, "end"}} {
		p := LibraryPage{Continuation: "end"}
		if err := p.collect(rows[test.start:], q, key); err != nil {
			t.Fatal(err)
		}
		if len(p.Items) != test.want || p.Continuation != test.reason || p.HasMore != (test.last != 0) {
			t.Fatal(test.start, p.Continuation, len(p.Items))
		}
		if test.last == 0 {
			continue
		}
		got, err := decodeKey(p.NextCursor, "owner/1")
		if err != nil || got.ID != int64(test.last) || !got.At.Equal(rows[0].UpdateTime) {
			t.Fatal(got, err)
		}
		if _, err := decodeKey(p.NextCursor, "owner/2"); err == nil {
			t.Fatal("foreign cursor accepted")
		}
	}
}
