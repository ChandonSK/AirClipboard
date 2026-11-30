package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Minimal valid 1x1 PNG bytes.
var samplePNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func newTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return NewServer(store, "5003", false), dir
}

func TestTextCreateListDeleteAndPersist(t *testing.T) {
	srv, dir := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/items", "application/json", strings.NewReader(`{"text":"hello sqlite lan"}`))
	if err != nil {
		t.Fatalf("POST /api/items: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	var created ClipItem
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.Kind != "text" || created.Text != "hello sqlite lan" || created.ID == "" {
		t.Fatalf("unexpected created item: %+v", created)
	}

	// Verify SQLite DB file exists and survives Store reopen.
	if _, err := os.Stat(filepath.Join(dir, "airclipboard.db")); err != nil {
		t.Fatalf("expected airclipboard.db to exist: %v", err)
	}
	reloaded, err := NewStore(dir)
	if err != nil {
		t.Fatalf("reload store: %v", err)
	}
	defer reloaded.Close()
	got, err := reloaded.List("", "", "", "", 50, 0)
	if err != nil || len(got.Items) != 1 || got.Items[0].ID != created.ID || got.Items[0].CreatedDate == "" {
		t.Fatalf("expected persisted item with createdDate, got %+v err=%v", got, err)
	}

	// Delete the item.
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/items/"+created.ID, nil)
	delResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE /api/items: %v", err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d", delResp.StatusCode)
	}

	listResp, err := http.Get(ts.URL + "/api/items")
	if err != nil {
		t.Fatalf("GET /api/items: %v", err)
	}
	defer listResp.Body.Close()
	var res ListResult
	if err := json.NewDecoder(listResp.Body).Decode(&res); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if res.Total != 0 || len(res.Items) != 0 {
		t.Fatalf("expected 0 items after delete, got %+v", res)
	}
}

func TestSearchFilterAndPagination(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	base := time.Now().Add(-10 * time.Minute)
	for i := 1; i <= 5; i++ {
		if err := srv.store.Add(ClipItem{
			ID:        fmt.Sprintf("txt-%d", i),
			Kind:      "text",
			Text:      fmt.Sprintf("alpha snippet %d", i),
			Device:    "Linux",
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		}); err != nil {
			t.Fatalf("add text: %v", err)
		}
	}
	if err := srv.store.Add(ClipItem{
		ID:        "img-1",
		Kind:      "image",
		ImageURL:  "/uploads/img-1.png",
		FileName:  "img-1.png",
		Device:    "Android",
		CreatedAt: base.Add(10 * time.Second),
	}); err != nil {
		t.Fatalf("add image: %v", err)
	}

	// Filter by kind=image.
	resp, err := http.Get(ts.URL + "/api/items?kind=image")
	if err != nil {
		t.Fatalf("GET kind=image: %v", err)
	}
	var imgRes ListResult
	_ = json.NewDecoder(resp.Body).Decode(&imgRes)
	resp.Body.Close()
	if imgRes.Total != 1 || len(imgRes.Items) != 1 || imgRes.Items[0].ID != "img-1" {
		t.Fatalf("unexpected image filter result: %+v", imgRes)
	}

	// Search by query + pagination.
	resp2, err := http.Get(ts.URL + "/api/items?q=alpha&limit=2&offset=0")
	if err != nil {
		t.Fatalf("GET q=alpha: %v", err)
	}
	var page1 ListResult
	_ = json.NewDecoder(resp2.Body).Decode(&page1)
	resp2.Body.Close()
	if page1.Total != 5 || len(page1.Items) != 2 || !page1.HasMore {
		t.Fatalf("unexpected page1: %+v", page1)
	}
	if page1.Items[0].ID != "txt-5" || page1.Items[1].ID != "txt-4" {
		t.Fatalf("expected newest first ordering, got %+v", page1.Items)
	}
}

func TestLegacyJSONMigration(t *testing.T) {
	dir := t.TempDir()
	legacy := []ClipItem{{
		ID:        "legacy-1",
		Kind:      "text",
		Text:      "migrated from json",
		Device:    "Windows",
		CreatedAt: time.Now(),
	}}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(filepath.Join(dir, "items.json"), raw, 0o644); err != nil {
		t.Fatalf("write legacy items.json: %v", err)
	}

	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	defer store.Close()

	res, err := store.List("", "", "", "", 50, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if res.Total != 1 || res.Items[0].Text != "migrated from json" {
		t.Fatalf("expected migrated item, got %+v", res)
	}
}

func TestDateRangeFilter(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	dates := []string{"2026-11-10", "2026-11-15", "2026-11-25"}
	for i, d := range dates {
		parsed, _ := time.ParseInLocation("2006-01-02", d, time.Local)
		if err := srv.store.Add(ClipItem{
			ID:          fmt.Sprintf("d-%d", i),
			Kind:        "text",
			Text:        "clip on " + d,
			CreatedDate: d,
			CreatedAt:   parsed.Add(12 * time.Hour),
		}); err != nil {
			t.Fatalf("add clip: %v", err)
		}
	}

	resp, err := http.Get(ts.URL + "/api/items?from=2026-11-12&to=2026-11-20")
	if err != nil {
		t.Fatalf("GET date range: %v", err)
	}
	defer resp.Body.Close()
	var res ListResult
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if res.Total != 1 || len(res.Items) != 1 || res.Items[0].CreatedDate != "2026-11-15" {
		t.Fatalf("expected only 2026-11-15 item, got %+v", res)
	}
}

func TestImageUploadServeAndDeleteCleansFile(t *testing.T) {
	srv, dir := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("image", "shot.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := part.Write(samplePNG); err != nil {
		t.Fatalf("write png: %v", err)
	}
	mw.Close()

	resp, err := http.Post(ts.URL+"/api/items", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("POST image: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	var created ClipItem
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode image item: %v", err)
	}

	imgResp, err := http.Get(ts.URL + created.ImageURL)
	if err != nil {
		t.Fatalf("GET image: %v", err)
	}
	gotBytes, _ := io.ReadAll(imgResp.Body)
	imgResp.Body.Close()
	if imgResp.StatusCode != http.StatusOK || !bytes.Equal(gotBytes, samplePNG) {
		t.Fatalf("served image mismatch: status=%d len=%d", imgResp.StatusCode, len(gotBytes))
	}

	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/items/"+created.ID, nil)
	delResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE image: %v", err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d", delResp.StatusCode)
	}

	storedPath := filepath.Join(dir, "uploads", created.FileName)
	if _, err := os.Stat(storedPath); !os.IsNotExist(err) {
		t.Fatalf("expected uploaded file to be removed, stat err=%v", err)
	}
}

func TestValidationRejectsEmptyTextAndNonImage(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/items", "application/json", strings.NewReader(`{"text":"   "}`))
	if err != nil {
		t.Fatalf("POST empty text: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for empty text, got %d", resp.StatusCode)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("image", "evil.html")
	_, _ = part.Write([]byte("<html><script>alert(1)</script></html>"))
	mw.Close()

	imgResp, err := http.Post(ts.URL+"/api/items", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("POST non-image: %v", err)
	}
	imgResp.Body.Close()
	if imgResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for non-image upload, got %d", imgResp.StatusCode)
	}
}

func TestTxtFileUploadAndValidation(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Valid UTF-8 .txt upload with BOM.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, _ := mw.CreateFormFile("txt", "notes.txt")
	_, _ = part.Write(append([]byte{0xEF, 0xBB, 0xBF}, []byte("line 1\nline 2")...))
	mw.Close()

	resp, err := http.Post(ts.URL+"/api/items", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("POST .txt: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for .txt upload, got %d", resp.StatusCode)
	}
	var created ClipItem
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode created: %v", err)
	}
	if created.Kind != "text" || created.FileName != "notes.txt" || created.Text != "line 1\nline 2" {
		t.Fatalf("unexpected .txt item: %+v", created)
	}

	// Reject binary file disguised as .txt.
	var badBody bytes.Buffer
	badMW := multipart.NewWriter(&badBody)
	badPart, _ := badMW.CreateFormFile("txt", "binary.txt")
	_, _ = badPart.Write([]byte{0x00, 0x01, 0x02, 0xff})
	badMW.Close()

	badResp, err := http.Post(ts.URL+"/api/items", badMW.FormDataContentType(), &badBody)
	if err != nil {
		t.Fatalf("POST binary .txt: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for binary .txt, got %d", badResp.StatusCode)
	}
}

func TestGenericFileUploadServeAndDelete(t *testing.T) {
	srv, dir := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	payload := []byte("%PDF-1.4\n%sample pdf payload")
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("file", "report.pdf")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write(payload)
	mw.Close()

	resp, err := http.Post(ts.URL+"/api/items", mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatalf("POST generic file: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}

	var created ClipItem
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode file item: %v", err)
	}
	if created.Kind != "file" || created.FileName != "report.pdf" || created.FileURL == "" {
		t.Fatalf("unexpected file item: %+v", created)
	}

	// Verify file filter works.
	listResp, err := http.Get(ts.URL + "/api/items?kind=file")
	if err != nil {
		t.Fatalf("GET kind=file: %v", err)
	}
	var res ListResult
	_ = json.NewDecoder(listResp.Body).Decode(&res)
	listResp.Body.Close()
	if res.Total != 1 || res.Items[0].ID != created.ID {
		t.Fatalf("expected 1 file item, got %+v", res)
	}

	// Verify download sets attachment disposition and sandbox CSP.
	dlResp, err := http.Get(ts.URL + created.FileURL + "?dl=1&name=" + created.FileName)
	if err != nil {
		t.Fatalf("GET file download: %v", err)
	}
	dlBytes, _ := io.ReadAll(dlResp.Body)
	dlResp.Body.Close()
	if dlResp.StatusCode != http.StatusOK || !bytes.Equal(dlBytes, payload) {
		t.Fatalf("download mismatch: status=%d len=%d", dlResp.StatusCode, len(dlBytes))
	}
	if !strings.Contains(dlResp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected attachment disposition, got %q", dlResp.Header.Get("Content-Disposition"))
	}
	if dlResp.Header.Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("expected sandbox CSP header, got %q", dlResp.Header.Get("Content-Security-Policy"))
	}

	// Delete removes the stored file from disk.
	req, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/items/"+created.ID, nil)
	delResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("DELETE file: %v", err)
	}
	delResp.Body.Close()

	storedPath := filepath.Join(dir, "uploads", filepath.Base(created.FileURL))
	if _, err := os.Stat(storedPath); !os.IsNotExist(err) {
		t.Fatalf("expected stored file to be removed, stat err=%v", err)
	}
}

func TestEnsureSelfSignedCert(t *testing.T) {
	dir := t.TempDir()
	certPath := filepath.Join(dir, "cert.pem")
	keyPath := filepath.Join(dir, "key.pem")

	if err := ensureSelfSignedCert(certPath, keyPath); err != nil {
		t.Fatalf("ensureSelfSignedCert: %v", err)
	}
	info1, err := os.Stat(certPath)
	if err != nil {
		t.Fatalf("cert missing: %v", err)
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("key missing: %v", err)
	}
	if !certCoversCurrentLAN(certPath, getLANIPs()) {
		t.Fatalf("expected generated cert to cover current LAN IPs")
	}

	// Second call should reuse the existing certificate rather than regenerating it.
	if err := ensureSelfSignedCert(certPath, keyPath); err != nil {
		t.Fatalf("ensureSelfSignedCert reuse: %v", err)
	}
	info2, _ := os.Stat(certPath)
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatalf("expected cert to be reused without regeneration")
	}
}

func TestQuickPostLastAndByOrderOrID(t *testing.T) {
	srv, _ := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// /last returns 404 when empty.
	emptyResp, err := http.Get(ts.URL + "/last")
	if err != nil {
		t.Fatalf("GET /last empty: %v", err)
	}
	emptyResp.Body.Close()
	if emptyResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on empty /last, got %d", emptyResp.StatusCode)
	}

	// Post raw plain text via POST /post.
	p1, err := http.Post(ts.URL+"/post", "text/plain", strings.NewReader("first raw clip"))
	if err != nil {
		t.Fatalf("POST /post 1: %v", err)
	}
	var item1 ClipItem
	_ = json.NewDecoder(p1.Body).Decode(&item1)
	p1.Body.Close()
	if p1.StatusCode != http.StatusCreated || item1.Text != "first raw clip" {
		t.Fatalf("unexpected item1: status=%d item=%+v", p1.StatusCode, item1)
	}

	time.Sleep(5 * time.Millisecond)

	// Post a second clip via POST /post (form-urlencoded style, like curl -d).
	p2, err := http.Post(ts.URL+"/post", "application/x-www-form-urlencoded", strings.NewReader("second raw clip"))
	if err != nil {
		t.Fatalf("POST /post 2: %v", err)
	}
	var item2 ClipItem
	_ = json.NewDecoder(p2.Body).Decode(&item2)
	p2.Body.Close()
	if p2.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on second post, got %d", p2.StatusCode)
	}

	// GET /last returns raw text of newest clip.
	lastResp, err := http.Get(ts.URL + "/last")
	if err != nil {
		t.Fatalf("GET /last: %v", err)
	}
	lastBody, _ := io.ReadAll(lastResp.Body)
	lastResp.Body.Close()
	if lastResp.StatusCode != http.StatusOK || string(lastBody) != "second raw clip" {
		t.Fatalf("expected newest raw text, got status=%d body=%q", lastResp.StatusCode, string(lastBody))
	}

	// GET /last?json=1 returns JSON metadata.
	lastJSONResp, err := http.Get(ts.URL + "/last?json=1")
	if err != nil {
		t.Fatalf("GET /last?json=1: %v", err)
	}
	var lastItem ClipItem
	_ = json.NewDecoder(lastJSONResp.Body).Decode(&lastItem)
	lastJSONResp.Body.Close()
	if lastItem.ID != item2.ID {
		t.Fatalf("expected item2 in /last?json=1, got %+v", lastItem)
	}

	// GET /id/2 returns the 2nd newest item (item1) by order.
	ordResp, err := http.Get(ts.URL + "/id/2")
	if err != nil {
		t.Fatalf("GET /id/2: %v", err)
	}
	ordBody, _ := io.ReadAll(ordResp.Body)
	ordResp.Body.Close()
	if ordResp.StatusCode != http.StatusOK || string(ordBody) != "first raw clip" {
		t.Fatalf("expected 2nd newest item 'first raw clip', got status=%d body=%q", ordResp.StatusCode, string(ordBody))
	}

	// GET /id/<exact-id> also resolves by exact ID.
	idResp, err := http.Get(ts.URL + "/id/" + item1.ID)
	if err != nil {
		t.Fatalf("GET /id/<id>: %v", err)
	}
	idBody, _ := io.ReadAll(idResp.Body)
	idResp.Body.Close()
	if idResp.StatusCode != http.StatusOK || string(idBody) != "first raw clip" {
		t.Fatalf("expected exact ID item 'first raw clip', got status=%d body=%q", idResp.StatusCode, string(idBody))
	}
}

func TestLANOnlyMiddleware(t *testing.T) {
	srv, _ := newTestServer(t)
	handler := srv.Handler()

	cases := []struct {
		remoteAddr string
		wantStatus int
	}{
		{"127.0.0.1:54321", http.StatusOK},
		{"[::1]:54321", http.StatusOK},
		{"192.168.3.50:54321", http.StatusOK},
		{"10.0.0.12:54321", http.StatusOK},
		{"172.16.5.10:54321", http.StatusOK},
		{"8.8.8.8:54321", http.StatusForbidden},
		{"1.1.1.1:54321", http.StatusForbidden},
	}

	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/api/info", nil)
		req.RemoteAddr = tc.remoteAddr
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.wantStatus {
			t.Errorf("RemoteAddr=%s: expected %d, got %d", tc.remoteAddr, tc.wantStatus, rec.Code)
		}
	}
}
