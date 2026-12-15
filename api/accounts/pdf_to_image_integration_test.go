package accounts_test

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image/png"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mcoder2014/home_server/api/pdftoimage"
	"github.com/mcoder2014/home_server/config"
	"github.com/mcoder2014/home_server/data"
	"github.com/stretchr/testify/require"
)

func TestHTTPPDFToImage(t *testing.T) {
	sandbox := os.Getenv("HS_PDF_SANDBOX")
	if sandbox == "" {
		t.Skip("requires the Linux PDF renderer")
	}
	f := newHTTPFixture(t)
	root := t.TempDir()
	f.conf.TempFiles = config.TempFilesConfig{Enabled: true, StorageRoot: filepath.Join(root, "uploads"), ChunkBytes: 16 << 20, UploadTTLHours: 24}
	f.conf.PDFToImage = config.PDFToImageConfig{Enabled: true, WorkRoot: filepath.Join(root, "pdf"), SandboxPath: sandbox, ToolsRoot: os.Getenv("HS_PDF_TOOLS"), MaxFileBytes: 2 << 30, MaxPages: 10000, MaxDPI: 1200, MaxImagePixels: 1e9, MaxPNGEdge: 500000, RenderWorkers: 2, PreviewWorkers: 1, MaxPendingExportsPerUser: 1000, StallTimeoutSeconds: 90, SourceTTLSeconds: 7200, SourceMaxTTLSeconds: 86400, ResultTTLSeconds: 86400}
	snapshot := config.Runtime()
	config.SetGlobalConfig(f.conf)
	require.NoError(t, config.StoreRuntimeSnapshot(snapshot))
	require.NoError(t, pdftoimage.InitRouter())
	data.ForRange(func(method, path string, chain ...gin.HandlerFunc) {
		if strings.HasPrefix(path, "/api/temp-files") || strings.HasPrefix(path, "/api/pdf/to_image/") {
			f.router.Handle(method, path, chain...)
		}
	})
	owner := f.login(f.owner, integrationPassword)
	member := f.login(f.member, integrationPassword)
	const pdf = "/api/pdf/to_image"
	const files = "/api/temp-files"
	requireDenied(t, f.request("GET", pdf+"/exports", nil, nil, nil))
	requireDenied(t, f.request("POST", files, owner, nil, map[string]string{"X-CSRF-Token": ""}))
	requireDenied(t, f.request("POST", files, owner, nil, map[string]string{"Origin": "https://foreign.example.test"}))
	var body bytes.Buffer
	body.WriteString("%PDF-1.4\n")
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 120 180] /Resources << >> >>"}
	var offsets []int
	for i, o := range objects {
		offsets = append(offsets, body.Len())
		fmt.Fprintf(&body, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := body.Len()
	body.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, n := range offsets {
		fmt.Fprintf(&body, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&body, "trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	input := gin.H{"client_request_id": "input", "files": []gin.H{{"client_key": "1", "name": "旅行手记 v2.1.PDF", "purpose": "pdf_to_image", "retention": "after_use", "size_bytes": body.Len()}}}
	got := requireSuccess(t, f.request("POST", files, owner, input, nil))
	id := object(got["files"].([]interface{})[0])["temp_file_id"].(string)
	src := files + "/" + id + "/content"
	digest := fmt.Sprintf("%x", sha256.Sum256(body.Bytes()))
	headers := map[string]string{"Content-Type": "application/octet-stream", "Content-Range": fmt.Sprintf("bytes 0-%d/%d", body.Len()-1, body.Len()), "X-Chunk-SHA256": digest, "X-File-SHA256": digest}
	requireSuccess(t, f.request("PUT", src, owner, body.Bytes(), headers))
	requireDenied(t, f.request("GET", src, owner, nil, nil))
	inspect := gin.H{"source_temp_file_id": id}
	requireDenied(t, f.request("POST", pdf+"/inspect", member, inspect, nil))
	doc := requireSuccess(t, f.request("POST", pdf+"/inspect", owner, inspect, nil))
	require.EqualValues(t, 1, number(doc["page_count"]))
	thumb := pdf + "/thumbnails/" + id + "/1"
	requireDenied(t, f.request("GET", thumb, member, nil, nil))
	require.Equal(t, "image/jpeg", f.request("GET", thumb, owner, nil, nil).Header.Get("Content-Type"))
	opts := gin.H{"source_temp_file_id": id, "client_request_id": "export", "mode": "separate", "size": gin.H{"unit": "dpi", "value": 144}, "fit": "original", "format": "png", "background": "white", "pages": []gin.H{{"number": 1}}}
	requireSuccess(t, f.request("POST", pdf+"/preview", owner, opts, nil))
	created := requireSuccess(t, f.request("POST", pdf+"/exports", owner, opts, nil))
	path := pdf + "/exports/" + created["pdf_to_image_export_id"].(string)
	requireDenied(t, f.request("GET", path, member, nil, nil))
	var info map[string]interface{}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		info = requireSuccess(t, f.request("GET", path, owner, nil, nil))
		if info["status"] == "completed" || info["status"] == "failed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.Equal(t, "completed", info["status"], "%v", info["message"])
	out := object(info["outputs"].([]interface{})[0])
	require.Equal(t, "旅行手记 v2.1.png", out["name"])
	download := files + "/" + out["temp_file_id"].(string) + "/content"
	requireDenied(t, f.request("GET", files+"/"+id, owner, nil, nil))
	requireDenied(t, f.request("HEAD", download, nil, nil, nil))
	requireDenied(t, f.request("GET", download, member, nil, map[string]string{"Range": "bytes=0-2"}))
	require.Equal(t, 200, f.request("HEAD", download, owner, nil, nil).Status)
	partial := f.request("GET", download, owner, nil, map[string]string{"Range": "bytes=0-2"})
	require.Equal(t, 206, partial.Status)
	require.Len(t, partial.Raw, 3)
	response := f.request("GET", download, owner, nil, nil)
	disposition, params, err := mime.ParseMediaType(response.Header.Get("Content-Disposition"))
	require.NoError(t, err)
	require.Equal(t, "attachment", disposition)
	require.Equal(t, out["name"], params["filename"])
	image, err := png.Decode(bytes.NewReader(response.Raw))
	require.NoError(t, err)
	require.Equal(t, 240, image.Bounds().Dx())
	require.Equal(t, 360, image.Bounds().Dy())
	requireDenied(t, f.request("DELETE", path, member, nil, nil))
	requireSuccess(t, f.request("DELETE", path, owner, nil, nil))
	requireDenied(t, f.request("GET", download, owner, nil, nil))
}
