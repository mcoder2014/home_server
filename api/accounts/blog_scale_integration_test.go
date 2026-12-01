package accounts_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/mcoder2014/home_server/domain/db"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const scaleEpoch int64 = 1_700_000_000_000_000

type blogScaleStatement struct {
	query string
	args  []interface{}
}

// Observe the production count and combined page query, so EXPLAIN uses the same
// projection, cursor, limit and bound parameters that the real HTTP handlers use.
func captureBlogScaleStatements(t *testing.T) func() (blogScaleStatement, blogScaleStatement) {
	t.Helper()
	var mu sync.Mutex
	var count, page blogScaleStatement
	observe := func(tx *gorm.DB) {
		query := tx.Statement.SQL.String()
		if !strings.Contains(query, "blog_posts") {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(strings.ToUpper(query), "COUNT(*)") {
			count = blogScaleStatement{query, append([]interface{}(nil), tx.Statement.Vars...)}
		} else if strings.Contains(query, "UNION ALL") {
			page = blogScaleStatement{query, append([]interface{}(nil), tx.Statement.Vars...)}
		}
	}
	callbacks := db.MasterDB().Callback()
	const observer = "test:capture_blog_scale_query"
	require.NoError(t, callbacks.Query().After("gorm:query").Register(observer, observe))
	require.NoError(t, callbacks.Row().After("gorm:row").Register(observer, observe))
	t.Cleanup(func() {
		require.NoError(t, callbacks.Query().Remove(observer))
		require.NoError(t, callbacks.Row().Remove(observer))
	})
	return func() (blogScaleStatement, blogScaleStatement) {
		mu.Lock()
		defer mu.Unlock()
		return count, page
	}
}

// Seed in bounded, ordered 25k-row transactions. A second owner supplies other
// public and private posts. Three adjacent articles share a publication time.
func seedBlogScale(t *testing.T, database *sql.DB, ownerID int64, idBase, before, after int) {
	t.Helper()
	const batchSize = 25_000
	const insert = `INSERT INTO blog_posts
		(id, owner_user_id, author_user_id, body_json, visibility, published_at, source_url, content_hash)
		WITH RECURSIVE small(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM small WHERE n<999),
		groups_of_1000(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM groups_of_1000 WHERE n<24)
		SELECT ? + s.n, ?, ?, '[{"type":"paragraph","text":"scale fixture"}]',
		    IF(MOD(? + s.n,4)=0,'owner','authenticated'), ? + ((? + s.n) DIV 3), '', REPEAT('0',64)
		FROM (SELECT small.n + groups_of_1000.n*1000 AS n FROM small CROSS JOIN groups_of_1000) AS s
		WHERE s.n < ? ORDER BY s.n`
	for before < after {
		n := after - before
		if n > batchSize {
			n = batchSize
		}
		start := before + 1
		result, err := database.Exec(insert, idBase+start, ownerID, ownerID, start, scaleEpoch, start, n)
		require.NoError(t, err)
		written, err := result.RowsAffected()
		require.NoError(t, err)
		require.EqualValues(t, n, written)
		before += n
	}
}

func explainBlogScale(t *testing.T, database *sql.DB, size int, name string, statement blogScaleStatement, maria bool) string {
	t.Helper()
	require.NotEmpty(t, statement.query)
	var plan string
	mode := "EXPLAIN ANALYZE"
	if maria {
		mode = "ANALYZE FORMAT=JSON"
	}
	err := database.QueryRow(mode+" "+statement.query, statement.args...).Scan(&plan)
	require.NoError(t, err)
	if maria {
		// Report actual table access; possible_keys can also name an unused index.
		var parsed interface{}
		require.NoError(t, json.Unmarshal([]byte(plan), &parsed))
		var lines []string
		var visit func(interface{})
		visit = func(node interface{}) {
			switch n := node.(type) {
			case map[string]interface{}:
				if table, ok := n["table_name"]; ok {
					lines = append(lines, fmt.Sprintf("table=%v key=%v type=%v rows=%v loops=%v", table, n["key"], n["access_type"], n["r_rows"], n["r_loops"]))
				}
				for _, child := range n {
					visit(child)
				}
			case []interface{}:
				for _, child := range n {
					visit(child)
				}
			}
		}
		visit(parsed)
		sort.Strings(lines)
		plan = strings.Join(lines, "\n")
	}
	t.Logf("size=%d %s %s\n%s", size, name, mode, plan)
	return plan
}

// Time five exact counts and five deep-cursor HTTP reads with warmed data, then
// inspect MySQL's actual index scans and row counts for each production query.
func measureBlogScale(t *testing.T, f *httpFixture, owner *browserSession, size int, captured func() (blogScaleStatement, blogScaleStatement), maria bool) {
	t.Helper()
	count, _ := captured()
	require.NotEmpty(t, count.query)
	_, err := f.database.Exec("ANALYZE TABLE blog_posts")
	require.NoError(t, err)
	mid := int64(size / 2)
	pageURL := fmt.Sprintf("/api/blogs/posts?limit=20&cursor=%d:%d", scaleEpoch+mid/3, mid)
	var counts, pages []time.Duration
	for i := 0; i < 6; i++ {
		begin := time.Now()
		var records int
		require.NoError(t, f.database.QueryRow(count.query, count.args...).Scan(&records))
		countTime := time.Since(begin)
		require.Equal(t, size, records)
		begin = time.Now()
		page := requireSuccess(t, f.request("GET", pageURL, owner, nil, nil))
		pageTime := time.Since(begin)
		require.Len(t, page["items"], 20)
		require.NotEmpty(t, page["next_cursor"])
		if i > 0 {
			counts = append(counts, countTime)
			pages = append(pages, pageTime)
		}
	}
	sort.Slice(counts, func(i, j int) bool { return counts[i] < counts[j] })
	sort.Slice(pages, func(i, j int) bool { return pages[i] < pages[j] })
	t.Logf("size=%d count_median=%v count_max=%v cursor_http_median=%v cursor_http_max=%v n=5", size, counts[2], counts[4], pages[2], pages[4])
	_, page := captured()
	require.NotEmpty(t, page.query)
	countPlan := explainBlogScale(t, f.database, size, "owner-count", count, maria)
	require.True(t, strings.Contains(countPlan, "uk_blog_owner_request") || strings.Contains(countPlan, "idx_blog_owner_visibility_time"), countPlan)
	pagePlan := explainBlogScale(t, f.database, size, "time-cursor", page, maria)
	require.Contains(t, pagePlan, "idx_blog_visibility_time")
	require.Contains(t, pagePlan, "idx_blog_owner_visibility_time")
}

// Hold the real owner's account row until MySQL reports two different waiting
// transactions, then release the writers to contend for the one remaining slot.
func raceForFinalBlogSlot(t *testing.T, f *httpFixture, owner *browserSession, web, importer func() apiResponse, maria bool) {
	t.Helper()
	blocker, err := f.database.Begin()
	require.NoError(t, err)
	defer blocker.Rollback()
	var id int64
	require.NoError(t, blocker.QueryRow("SELECT id FROM user_account WHERE id=? FOR UPDATE", number(owner.ID)).Scan(&id))
	type result struct {
		name     string
		response apiResponse
		elapsed  time.Duration
	}
	out := make(chan result, 2)
	start := make(chan struct{})
	for name, run := range map[string]func() apiResponse{"browser": web, "import": importer} {
		go func(name string, run func() apiResponse) {
			<-start
			began := time.Now()
			r := run()
			out <- result{name, r, time.Since(began)}
		}(name, run)
	}
	began := time.Now()
	close(start)
	var waits int
	lockQuery := `SELECT COUNT(DISTINCT req.ENGINE_TRANSACTION_ID)
		FROM performance_schema.data_lock_waits w
		JOIN performance_schema.data_locks req ON req.ENGINE=w.ENGINE AND req.ENGINE_LOCK_ID=w.REQUESTING_ENGINE_LOCK_ID
		WHERE req.OBJECT_SCHEMA=DATABASE() AND req.OBJECT_NAME='user_account'`
	if maria {
		lockQuery = "SELECT COUNT(DISTINCT w.requesting_trx_id) FROM information_schema.INNODB_LOCK_WAITS w " +
			"JOIN information_schema.INNODB_LOCKS req ON req.lock_id=w.requested_lock_id " +
			"WHERE req.lock_table = CONCAT('`', DATABASE(), '`.`user_account`')"
	}
	require.Eventually(t, func() bool {
		err = f.database.QueryRow(lockQuery).Scan(&waits)
		return err != nil || waits == 2
	}, 15*time.Second, 10*time.Millisecond, "both requests must reach the owner lock")
	require.NoError(t, err)
	require.Equal(t, 2, waits)
	released := time.Now()
	require.NoError(t, blocker.Commit())
	t.Logf("size=999999 owner_waiters=%d barrier=%v", waits, released.Sub(began))
	statuses := []int{}
	for i := 0; i < 2; i++ {
		r := <-out
		statuses = append(statuses, r.response.Status)
		t.Logf("size=999999 writer=%s http=%d total=%v after_release=%v", r.name, r.response.Status, r.elapsed, time.Since(released))
		if r.response.Status == http.StatusCreated {
			require.Equal(t, "created", requireSuccess(t, r.response)["status"])
		}
	}
	require.ElementsMatch(t, []int{http.StatusCreated, http.StatusTooManyRequests}, statuses)
}

func TestHTTPBlogMillionPostQuotaAndPlans(t *testing.T) {
	if os.Getenv("BLOGS_SCALE_TEST") != "1" {
		t.Skip("set BLOGS_SCALE_TEST=1 for the opt-in million-post workload")
	}
	dsn, err := mysql.ParseDSN(os.Getenv("ACCOUNTS_HTTP_TEST_DSN"))
	require.NoError(t, err)
	require.Equal(t, "home_server_accounts_http_test_blog_scale", dsn.DBName, "use an isolated scale-test database")
	f := newBlogPostsFixture(t)
	var serverVersion string
	require.NoError(t, f.database.QueryRow("SELECT VERSION()").Scan(&serverVersion))
	maria := strings.Contains(serverVersion, "MariaDB")
	t.Logf("server=%s", serverVersion)
	admin := f.login(f.owner, integrationPassword)
	owner := f.login(f.member, integrationPassword)
	auth, _ := blogImporter(t, f, admin, owner)
	captured := captureBlogScaleStatements(t)
	const timestamp = "2024-12-03T10:30:00Z"
	imported := map[string]interface{}{"author": map[string]string{"display_name": "规模测试作者"}, "source_url": "https://example.org/scale", "body": []map[string]string{{"type": "paragraph", "text": "导入测试"}}, "published_at": timestamp, "source_updated_at": timestamp}
	importPost := func(key string) apiResponse {
		return f.request("PUT", "/api/blogs/imports/example/001/posts/"+key, nil, imported, auth)
	}
	original := func(key string) apiResponse {
		return f.request("POST", "/api/blogs/posts", owner, map[string]interface{}{"client_request_id": key, "body": []map[string]string{{"type": "paragraph", "text": "原创测试"}}}, nil)
	}
	originalID := requireSuccess(t, original("scale-existing"))["id"]
	importID := requireSuccess(t, importPost("existing"))["id"]
	realCount, seeded, others := 2, 0, 0
	for _, size := range []int{662, 100_000, 999_999} {
		seedBlogScale(t, f.database, number(owner.ID), 0, seeded, size-realCount)
		seeded = size - realCount
		seedBlogScale(t, f.database, number(admin.ID), 2_000_000, others, size/5)
		others = size / 5
		if size == 999_999 {
			break
		}
		measureBlogScale(t, f, owner, size, captured, maria)
		var writes []time.Duration
		for i := 0; i < 5; i++ {
			began := time.Now()
			require.Equal(t, "created", requireSuccess(t, original(fmt.Sprintf("scale-%d-%d", size, i)))["status"])
			writes = append(writes, time.Since(began))
			realCount++
		}
		sort.Slice(writes, func(i, j int) bool { return writes[i] < writes[j] })
		t.Logf("size=%d create_http_median=%v create_http_max=%v n=5", size, writes[2], writes[4])
	}
	raceForFinalBlogSlot(t, f, owner, func() apiResponse { return original("final-browser") }, func() apiResponse { return importPost("final-import") }, maria)
	measureBlogScale(t, f, owner, 1_000_000, captured, maria)
	require.Equal(t, http.StatusTooManyRequests, original("over-limit").Status)
	require.Equal(t, http.StatusTooManyRequests, importPost("over-limit").Status)
	require.Equal(t, map[string]interface{}{"id": originalID, "status": "unchanged"}, requireSuccess(t, original("scale-existing")))
	require.Equal(t, map[string]interface{}{"id": importID, "status": "unchanged"}, requireSuccess(t, importPost("existing")))
	imported["title"] = "满额后的修订"
	imported["source_updated_at"] = "2024-12-04T10:30:00Z"
	require.Equal(t, map[string]interface{}{"id": importID, "status": "updated"}, requireSuccess(t, importPost("existing")))
	var final int
	require.NoError(t, f.database.QueryRow("SELECT COUNT(*) FROM blog_posts WHERE owner_user_id=?", number(owner.ID)).Scan(&final))
	require.Equal(t, 1_000_000, final)
}
