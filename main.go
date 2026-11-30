package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

//go:embed index.html
var indexHTML []byte

const (
	defaultMaxUploadMB = 200      // 200 MB default max upload size
	maxTextFileBytes   = 10 << 20 // 10 MB max .txt inline preview size
	multipartMemBytes  = 32 << 20 // 32 MB RAM threshold before spilling multipart to temp disk
	defaultLimit       = 50
	maxLimit           = 200
)

// ClipItem represents a shared text snippet, image, or file on the LAN clipboard.
type ClipItem struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"` // "text", "image", or "file"
	Text        string    `json:"text,omitempty"`
	ImageURL    string    `json:"imageUrl,omitempty"`
	FileURL     string    `json:"fileUrl,omitempty"`
	FileName    string    `json:"fileName,omitempty"`
	MimeType    string    `json:"mimeType,omitempty"`
	Size        int64     `json:"size,omitempty"`
	Device      string    `json:"device,omitempty"`
	CreatedDate string    `json:"createdDate"`
	CreatedAt   time.Time `json:"createdAt"`
}

// ListResult holds a paginated page of clips and total match metadata.
type ListResult struct {
	Items   []ClipItem `json:"items"`
	Total   int        `json:"total"`
	HasMore bool       `json:"hasMore"`
}

// Store manages SQLite-persisted clipboard items and SSE subscribers.
type Store struct {
	db          *sql.DB
	dataDir     string
	uploadsDir  string
	subMu       sync.Mutex
	subscribers map[chan struct{}]struct{}
}

func NewStore(dataDir string) (*Store, error) {
	uploadsDir := filepath.Join(dataDir, "uploads")
	if err := os.MkdirAll(uploadsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create uploads dir: %w", err)
	}

	dbPath := filepath.Join(dataDir, "airclipboard.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite db: %w", err)
	}
	// Single open connection avoids SQLITE_BUSY under concurrent writes while WAL speeds reads.
	db.SetMaxOpenConns(1)

	s := &Store{
		db:          db,
		dataDir:     dataDir,
		uploadsDir:  uploadsDir,
		subscribers: make(map[chan struct{}]struct{}),
	}
	if err := s.initSchema(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := s.migrateLegacyJSON(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) initSchema() error {
	pragmas := []string{
		`PRAGMA journal_mode=WAL;`,
		`PRAGMA synchronous=NORMAL;`,
		`PRAGMA busy_timeout=5000;`,
	}
	for _, p := range pragmas {
		if _, err := s.db.Exec(p); err != nil {
			return fmt.Errorf("exec pragma %q: %w", p, err)
		}
	}

	schema := `
	CREATE TABLE IF NOT EXISTS clips (
		id           TEXT PRIMARY KEY,
		kind         TEXT NOT NULL,
		text         TEXT NOT NULL DEFAULT '',
		image_url    TEXT NOT NULL DEFAULT '',
		file_url     TEXT NOT NULL DEFAULT '',
		file_name    TEXT NOT NULL DEFAULT '',
		mime_type    TEXT NOT NULL DEFAULT '',
		size         INTEGER NOT NULL DEFAULT 0,
		device       TEXT NOT NULL DEFAULT '',
		created_date TEXT NOT NULL DEFAULT '',
		created_at   INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS idx_clips_created_at ON clips (created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_clips_kind_created ON clips (kind, created_at DESC);
	`
	if _, err := s.db.Exec(schema); err != nil {
		return fmt.Errorf("init schema: %w", err)
	}
	if err := s.ensureColumn("file_url", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("ensure file_url column: %w", err)
	}
	if err := s.ensureCreatedDateColumn(); err != nil {
		return fmt.Errorf("ensure created_date column: %w", err)
	}
	if _, err := s.db.Exec(`CREATE INDEX IF NOT EXISTS idx_clips_created_date ON clips (created_date, created_at DESC)`); err != nil {
		return fmt.Errorf("create created_date index: %w", err)
	}
	return nil
}

func (s *Store) ensureColumn(colName, colDef string) error {
	rows, err := s.db.Query(`PRAGMA table_info(clips)`)
	if err != nil {
		return err
	}
	hasCol := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err == nil && name == colName {
			hasCol = true
		}
	}
	rows.Close()
	if !hasCol {
		_, err := s.db.Exec(fmt.Sprintf(`ALTER TABLE clips ADD COLUMN %s %s`, colName, colDef))
		return err
	}
	return nil
}

// ensureCreatedDateColumn adds and backfills created_date for databases created by earlier versions.
func (s *Store) ensureCreatedDateColumn() error {
	rows, err := s.db.Query(`PRAGMA table_info(clips)`)
	if err != nil {
		return err
	}
	hasCol := false
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err == nil && name == "created_date" {
			hasCol = true
		}
	}
	rows.Close()

	if !hasCol {
		if _, err := s.db.Exec(`ALTER TABLE clips ADD COLUMN created_date TEXT NOT NULL DEFAULT ''`); err != nil {
			return err
		}
	}

	// Backfill any rows missing created_date using their created_at timestamp.
	missing, err := s.db.Query(`SELECT id, created_at FROM clips WHERE created_date = ''`)
	if err != nil {
		return err
	}
	type rowData struct {
		id   string
		date string
	}
	var updates []rowData
	for missing.Next() {
		var id string
		var nano int64
		if err := missing.Scan(&id, &nano); err == nil {
			updates = append(updates, rowData{
				id:   id,
				date: time.Unix(0, nano).In(time.Local).Format("2006-01-02"),
			})
		}
	}
	missing.Close()

	for _, u := range updates {
		if _, err := s.db.Exec(`UPDATE clips SET created_date = ? WHERE id = ?`, u.date, u.id); err != nil {
			return err
		}
	}
	return nil
}

// migrateLegacyJSON imports items from an older items.json file if the DB is empty.
func (s *Store) migrateLegacyJSON() error {
	legacyPath := filepath.Join(s.dataDir, "items.json")
	raw, err := os.ReadFile(legacyPath)
	if errors.Is(err, os.ErrNotExist) || len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read legacy items.json: %w", err)
	}

	var count int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM clips`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	var legacy []ClipItem
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return fmt.Errorf("parse legacy items.json: %w", err)
	}

	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`
		INSERT OR IGNORE INTO clips (id, kind, text, image_url, file_name, mime_type, size, device, created_date, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	for _, it := range legacy {
		createdDate := it.CreatedDate
		if createdDate == "" {
			createdDate = it.CreatedAt.In(time.Local).Format("2006-01-02")
		}
		if _, err := stmt.Exec(
			it.ID, it.Kind, it.Text, it.ImageURL, it.FileName, it.MimeType, it.Size, it.Device,
			createdDate, it.CreatedAt.UnixNano(),
		); err != nil {
			stmt.Close()
			_ = tx.Rollback()
			return err
		}
	}
	stmt.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	_ = os.Rename(legacyPath, legacyPath+".migrated")
	return nil
}

func validISODate(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return "", false
	}
	return t.Format("2006-01-02"), true
}

func (s *Store) List(query, kind, fromDate, toDate string, limit, offset int) (ListResult, error) {
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	if offset < 0 {
		offset = 0
	}

	var where []string
	var args []any

	if kind == "text" || kind == "image" || kind == "file" {
		where = append(where, "kind = ?")
		args = append(args, kind)
	}

	if d, ok := validISODate(fromDate); ok {
		where = append(where, "created_date >= ?")
		args = append(args, d)
	}
	if d, ok := validISODate(toDate); ok {
		where = append(where, "created_date <= ?")
		args = append(args, d)
	}

	q := strings.TrimSpace(query)
	if q != "" {
		escaped := escapeLike(strings.ToLower(q))
		pattern := "%" + escaped + "%"
		where = append(where, "(LOWER(text) LIKE ? ESCAPE '\\' OR LOWER(device) LIKE ? ESCAPE '\\' OR LOWER(file_name) LIKE ? ESCAPE '\\')")
		args = append(args, pattern, pattern, pattern)
	}

	whereClause := ""
	if len(where) > 0 {
		whereClause = "WHERE " + strings.Join(where, " AND ")
	}

	var total int
	countSQL := "SELECT COUNT(*) FROM clips " + whereClause
	if err := s.db.QueryRow(countSQL, args...).Scan(&total); err != nil {
		return ListResult{}, err
	}

	listSQL := fmt.Sprintf(`
		SELECT id, kind, text, image_url, file_url, file_name, mime_type, size, device, created_date, created_at
		FROM clips
		%s
		ORDER BY created_at DESC
		LIMIT ? OFFSET ?
	`, whereClause)
	queryArgs := append(append([]any{}, args...), limit, offset)

	rows, err := s.db.Query(listSQL, queryArgs...)
	if err != nil {
		return ListResult{}, err
	}
	defer rows.Close()

	items := make([]ClipItem, 0)
	for rows.Next() {
		var it ClipItem
		var createdNano int64
		if err := rows.Scan(
			&it.ID, &it.Kind, &it.Text, &it.ImageURL, &it.FileURL, &it.FileName,
			&it.MimeType, &it.Size, &it.Device, &it.CreatedDate, &createdNano,
		); err != nil {
			return ListResult{}, err
		}
		it.CreatedAt = time.Unix(0, createdNano)
		if it.CreatedDate == "" {
			it.CreatedDate = it.CreatedAt.In(time.Local).Format("2006-01-02")
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return ListResult{}, err
	}

	return ListResult{
		Items:   items,
		Total:   total,
		HasMore: offset+len(items) < total,
	}, nil
}

func (s *Store) Add(item ClipItem) error {
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now()
	}
	if item.CreatedDate == "" {
		item.CreatedDate = item.CreatedAt.In(time.Local).Format("2006-01-02")
	}
	_, err := s.db.Exec(`
		INSERT INTO clips (id, kind, text, image_url, file_url, file_name, mime_type, size, device, created_date, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		item.ID, item.Kind, item.Text, item.ImageURL, item.FileURL, item.FileName,
		item.MimeType, item.Size, item.Device, item.CreatedDate, item.CreatedAt.UnixNano(),
	)
	if err != nil {
		return err
	}
	s.notify()
	return nil
}

func (s *Store) GetByPosition(pos int) (ClipItem, bool, error) {
	if pos < 1 {
		return ClipItem{}, false, nil
	}
	return s.scanSingleRow(`
		SELECT id, kind, text, image_url, file_url, file_name, mime_type, size, device, created_date, created_at
		FROM clips
		ORDER BY created_at DESC
		LIMIT 1 OFFSET ?
	`, pos-1)
}

func (s *Store) GetByID(id string) (ClipItem, bool, error) {
	return s.scanSingleRow(`
		SELECT id, kind, text, image_url, file_url, file_name, mime_type, size, device, created_date, created_at
		FROM clips
		WHERE id = ?
	`, id)
}

func (s *Store) scanSingleRow(query string, arg any) (ClipItem, bool, error) {
	var it ClipItem
	var createdNano int64
	err := s.db.QueryRow(query, arg).Scan(
		&it.ID, &it.Kind, &it.Text, &it.ImageURL, &it.FileURL, &it.FileName,
		&it.MimeType, &it.Size, &it.Device, &it.CreatedDate, &createdNano,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ClipItem{}, false, nil
	}
	if err != nil {
		return ClipItem{}, false, err
	}
	it.CreatedAt = time.Unix(0, createdNano)
	if it.CreatedDate == "" {
		it.CreatedDate = it.CreatedAt.In(time.Local).Format("2006-01-02")
	}
	return it, true, nil
}

func (s *Store) Delete(id string) (bool, error) {
	var kind, imageURL, fileURL, fileName string
	err := s.db.QueryRow(`SELECT kind, image_url, file_url, file_name FROM clips WHERE id = ?`, id).
		Scan(&kind, &imageURL, &fileURL, &fileName)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}

	res, err := s.db.Exec(`DELETE FROM clips WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return false, nil
	}

	s.removeStoredAsset(kind, imageURL, fileURL, fileName)
	s.notify()
	return true, nil
}

func (s *Store) removeStoredAsset(kind, imageURL, fileURL, fileName string) {
	var target string
	switch kind {
	case "image":
		if imageURL != "" {
			target = filepath.Base(imageURL)
		} else {
			target = filepath.Base(fileName)
		}
	case "file":
		if fileURL != "" {
			target = filepath.Base(fileURL)
		}
	}
	if target != "" && target != "." && target != ".." {
		_ = os.Remove(filepath.Join(s.uploadsDir, target))
	}
}

func (s *Store) ClearAll() error {
	rows, err := s.db.Query(`SELECT kind, image_url, file_url, file_name FROM clips WHERE kind IN ('image', 'file')`)
	if err != nil {
		return err
	}
	type asset struct {
		kind, imageURL, fileURL, fileName string
	}
	var assets []asset
	for rows.Next() {
		var a asset
		if err := rows.Scan(&a.kind, &a.imageURL, &a.fileURL, &a.fileName); err == nil {
			assets = append(assets, a)
		}
	}
	rows.Close()

	if _, err := s.db.Exec(`DELETE FROM clips`); err != nil {
		return err
	}
	for _, a := range assets {
		s.removeStoredAsset(a.kind, a.imageURL, a.fileURL, a.fileName)
	}
	s.notify()
	return nil
}

func (s *Store) subscribe() chan struct{} {
	ch := make(chan struct{}, 1)
	s.subMu.Lock()
	s.subscribers[ch] = struct{}{}
	s.subMu.Unlock()
	return ch
}

func (s *Store) unsubscribe(ch chan struct{}) {
	s.subMu.Lock()
	delete(s.subscribers, ch)
	s.subMu.Unlock()
	close(ch)
}

func (s *Store) notify() {
	s.subMu.Lock()
	for ch := range s.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	s.subMu.Unlock()
}

type Server struct {
	store          *Store
	port           string
	allowPublic    bool
	useTLS         bool
	maxUploadBytes int64
}

func NewServer(store *Store, port string, allowPublic bool) *Server {
	return &Server{
		store:          store,
		port:           port,
		allowPublic:    allowPublic,
		maxUploadBytes: defaultMaxUploadMB << 20,
	}
}

func (srv *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", srv.handleIndex)
	mux.HandleFunc("GET /last", srv.handleGetLast)
	mux.HandleFunc("GET /id/{ref}", srv.handleGetByRef)
	mux.HandleFunc("POST /post", srv.handleQuickPost)
	mux.HandleFunc("GET /api/info", srv.handleInfo)
	mux.HandleFunc("GET /api/items", srv.handleListItems)
	mux.HandleFunc("POST /api/items", srv.handleCreateItem)
	mux.HandleFunc("DELETE /api/items/{id}", srv.handleDeleteItem)
	mux.HandleFunc("DELETE /api/items", srv.handleClearItems)
	mux.HandleFunc("GET /api/events", srv.handleEvents)
	mux.HandleFunc("GET /uploads/{file}", srv.handleUploadServe)
	return srv.withSecurity(mux)
}

func (srv *Server) withSecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !srv.allowPublic && !isLANRemoteAddr(r.RemoteAddr) {
			http.Error(w, "forbidden: LAN access only", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// isLANRemoteAddr checks the TCP peer address directly (ignoring proxy headers)
// so public internet clients cannot access the clipboard even if port-forwarded.
func isLANRemoteAddr(remoteAddr string) bool {
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

func (srv *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(indexHTML)
}

func (srv *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	scheme := "http"
	if srv.useTLS {
		scheme = "https"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"port":        srv.port,
		"lanOnly":     !srv.allowPublic,
		"tls":         srv.useTLS,
		"maxUploadMB": srv.maxUploadBytes >> 20,
		"urls":        getLANURLs(srv.port, scheme),
	})
}

func (srv *Server) handleGetLast(w http.ResponseWriter, r *http.Request) {
	item, ok, err := srv.store.GetByPosition(1)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load latest clip")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no clips available")
		return
	}
	srv.serveClipResponse(w, r, item)
}

func (srv *Server) handleGetByRef(w http.ResponseWriter, r *http.Request) {
	ref := strings.TrimSpace(r.PathValue("ref"))
	if ref == "" {
		writeError(w, http.StatusBadRequest, "missing clip id or order")
		return
	}

	var (
		item ClipItem
		ok   bool
		err  error
	)
	if pos, convErr := strconv.Atoi(ref); convErr == nil && pos >= 1 && !strings.Contains(ref, "-") {
		item, ok, err = srv.store.GetByPosition(pos)
	} else {
		item, ok, err = srv.store.GetByID(ref)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load clip")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "clip not found")
		return
	}
	srv.serveClipResponse(w, r, item)
}

func (srv *Server) serveClipResponse(w http.ResponseWriter, r *http.Request, item ClipItem) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("json") == "1" || strings.Contains(r.Header.Get("Accept"), "application/json") {
		writeJSON(w, http.StatusOK, item)
		return
	}

	switch item.Kind {
	case "text":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, item.Text)
	case "image":
		stored := filepath.Base(item.ImageURL)
		if stored == "" || stored == "." || stored == ".." {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(srv.store.uploadsDir, stored))
	case "file":
		stored := filepath.Base(item.FileURL)
		if stored == "" || stored == "." || stored == ".." {
			http.NotFound(w, r)
			return
		}
		dlName := strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(item.FileName)
		if dlName == "" {
			dlName = stored
		}
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, dlName))
		w.Header().Set("Content-Security-Policy", "sandbox")
		http.ServeFile(w, r, filepath.Join(srv.store.uploadsDir, stored))
	default:
		writeJSON(w, http.StatusOK, item)
	}
}

func (srv *Server) handleQuickPost(w http.ResponseWriter, r *http.Request) {
	if srv.maxUploadBytes > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, srv.maxUploadBytes)
	}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	device := detectDevice(r.UserAgent())

	// Delegate JSON and multipart uploads to the standard creation flow (with smart file routing).
	if strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "multipart/form-data") {
		srv.handleCreateItem(w, r)
		return
	}

	// Accept raw plain text directly from curl -d / editors / scripts.
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxTextFileBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if len(raw) > maxTextFileBytes {
		writeError(w, http.StatusBadRequest, "text payload too large (max 10MB)")
		return
	}
	if strings.TrimSpace(string(raw)) == "" {
		writeError(w, http.StatusBadRequest, "request body cannot be empty")
		return
	}

	item := ClipItem{
		ID:        newID(),
		Kind:      "text",
		Text:      string(raw),
		Device:    device,
		CreatedAt: time.Now(),
	}
	if err := srv.store.Add(item); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save text item")
		return
	}
	if r.URL.Query().Get("raw") == "1" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, item.ID)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (srv *Server) handleListItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	kind := r.URL.Query().Get("kind")
	fromDate := r.URL.Query().Get("from")
	toDate := r.URL.Query().Get("to")
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))

	result, err := srv.store.List(q, kind, fromDate, toDate, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load items")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, result)
}

func (srv *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	if srv.maxUploadBytes > 0 {
		r.Body = http.MaxBytesReader(w, r.Body, srv.maxUploadBytes)
	}
	ct := r.Header.Get("Content-Type")
	device := detectDevice(r.UserAgent())

	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(multipartMemBytes); err != nil {
			limitMB := srv.maxUploadBytes >> 20
			if limitMB > 0 {
				writeError(w, http.StatusBadRequest, fmt.Sprintf("file too large or invalid form data (max %dMB)", limitMB))
			} else {
				writeError(w, http.StatusBadRequest, "invalid multipart form data")
			}
			return
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		if file, header, err := r.FormFile("image"); err == nil {
			defer file.Close()
			item, status, errMsg := srv.saveImageFile(file, header.Filename, header.Header.Get("Content-Type"), device)
			if errMsg != "" {
				writeError(w, status, errMsg)
				return
			}
			writeJSON(w, http.StatusCreated, item)
			return
		}
		if file, header, err := r.FormFile("txt"); err == nil {
			defer file.Close()
			item, status, errMsg := srv.saveTextFile(file, header.Filename, header.Header.Get("Content-Type"), device)
			if errMsg != "" {
				writeError(w, status, errMsg)
				return
			}
			writeJSON(w, http.StatusCreated, item)
			return
		}
		if file, header, err := r.FormFile("file"); err == nil {
			defer file.Close()
			var (
				item   ClipItem
				status int
				errMsg string
			)
			hMime := strings.ToLower(header.Header.Get("Content-Type"))
			ext := strings.ToLower(filepath.Ext(header.Filename))
			switch {
			case strings.HasPrefix(hMime, "image/") || ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" || ext == ".bmp":
				item, status, errMsg = srv.saveImageFile(file, header.Filename, hMime, device)
			case strings.HasPrefix(hMime, "text/plain") || ext == ".txt":
				item, status, errMsg = srv.saveTextFile(file, header.Filename, hMime, device)
			default:
				item, status, errMsg = srv.saveGenericFile(file, header.Filename, header.Header.Get("Content-Type"), device)
			}
			if errMsg != "" {
				writeError(w, status, errMsg)
				return
			}
			writeJSON(w, http.StatusCreated, item)
			return
		}
		text := strings.TrimSpace(r.FormValue("text"))
		if text == "" {
			writeError(w, http.StatusBadRequest, "text or file is required")
			return
		}
		item := ClipItem{
			ID:        newID(),
			Kind:      "text",
			Text:      text,
			Device:    device,
			CreatedAt: time.Now(),
		}
		if err := srv.store.Add(item); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to save text item")
			return
		}
		writeJSON(w, http.StatusCreated, item)
		return
	}

	var payload struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	text := strings.TrimSpace(payload.Text)
	if text == "" {
		writeError(w, http.StatusBadRequest, "text cannot be empty")
		return
	}
	item := ClipItem{
		ID:        newID(),
		Kind:      "text",
		Text:      text,
		Device:    device,
		CreatedAt: time.Now(),
	}
	if err := srv.store.Add(item); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save text item")
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (srv *Server) saveImageFile(src io.Reader, origName, headerMime, device string) (ClipItem, int, string) {
	// Read initial bytes to sniff real content type rather than trusting client headers alone.
	head := make([]byte, 512)
	n, err := io.ReadFull(src, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return ClipItem{}, http.StatusBadRequest, "failed to read uploaded image"
	}
	head = head[:n]
	if len(head) == 0 {
		return ClipItem{}, http.StatusBadRequest, "uploaded image is empty"
	}

	detectedMime := http.DetectContentType(head)
	ext, ok := allowedImageExt(detectedMime, headerMime, origName)
	if !ok {
		return ClipItem{}, http.StatusBadRequest, "unsupported image format (allowed: PNG, JPG, GIF, WebP, BMP)"
	}

	id := newID()
	storedName := id + ext
	destPath := filepath.Join(srv.store.uploadsDir, storedName)

	dst, err := os.Create(destPath)
	if err != nil {
		return ClipItem{}, http.StatusInternalServerError, "failed to store image"
	}

	writtenHead, err := dst.Write(head)
	if err != nil {
		dst.Close()
		_ = os.Remove(destPath)
		return ClipItem{}, http.StatusInternalServerError, "failed to write image"
	}
	writtenRest, err := io.Copy(dst, src)
	closeErr := dst.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(destPath)
		return ClipItem{}, http.StatusInternalServerError, "failed to save image"
	}

	item := ClipItem{
		ID:        id,
		Kind:      "image",
		ImageURL:  "/uploads/" + storedName,
		FileName:  storedName,
		MimeType:  detectedMime,
		Size:      int64(writtenHead) + writtenRest,
		Device:    device,
		CreatedAt: time.Now(),
	}
	if err := srv.store.Add(item); err != nil {
		_ = os.Remove(destPath)
		return ClipItem{}, http.StatusInternalServerError, "failed to record image item"
	}
	return item, http.StatusCreated, ""
}

func (srv *Server) saveTextFile(src io.Reader, origName, headerMime, device string) (ClipItem, int, string) {
	baseName := filepath.Base(strings.TrimSpace(origName))
	if !strings.EqualFold(filepath.Ext(baseName), ".txt") && !strings.HasPrefix(strings.ToLower(headerMime), "text/plain") {
		return ClipItem{}, http.StatusBadRequest, "only .txt plain-text files are supported"
	}

	raw, err := io.ReadAll(io.LimitReader(src, maxTextFileBytes+1))
	if err != nil {
		return ClipItem{}, http.StatusBadRequest, "failed to read .txt file"
	}
	if len(raw) > maxTextFileBytes {
		return ClipItem{}, http.StatusBadRequest, ".txt file too large (max 10MB)"
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return ClipItem{}, http.StatusBadRequest, ".txt file is empty"
	}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return ClipItem{}, http.StatusBadRequest, "file must be valid UTF-8 plain text"
	}

	// Strip UTF-8 BOM if present so copied text stays clean.
	clean := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	if baseName == "" || baseName == "." || baseName == ".." {
		baseName = "clip.txt"
	}

	item := ClipItem{
		ID:        newID(),
		Kind:      "text",
		Text:      string(clean),
		FileName:  baseName,
		MimeType:  "text/plain; charset=utf-8",
		Size:      int64(len(clean)),
		Device:    device,
		CreatedAt: time.Now(),
	}
	if err := srv.store.Add(item); err != nil {
		return ClipItem{}, http.StatusInternalServerError, "failed to save .txt item"
	}
	return item, http.StatusCreated, ""
}

func (srv *Server) saveGenericFile(src io.Reader, origName, headerMime, device string) (ClipItem, int, string) {
	baseName := filepath.Base(strings.TrimSpace(origName))
	if baseName == "" || baseName == "." || baseName == ".." {
		baseName = "shared-file.bin"
	}

	ext := sanitizeExt(filepath.Ext(baseName))
	id := newID()
	storedName := id + ext
	destPath := filepath.Join(srv.store.uploadsDir, storedName)

	dst, err := os.Create(destPath)
	if err != nil {
		return ClipItem{}, http.StatusInternalServerError, "failed to store file"
	}

	head := make([]byte, 512)
	n, err := io.ReadFull(src, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		dst.Close()
		_ = os.Remove(destPath)
		return ClipItem{}, http.StatusBadRequest, "failed to read uploaded file"
	}
	head = head[:n]

	var total int64
	if len(head) > 0 {
		wn, werr := dst.Write(head)
		total += int64(wn)
		if werr != nil {
			dst.Close()
			_ = os.Remove(destPath)
			return ClipItem{}, http.StatusInternalServerError, "failed to write file"
		}
	}
	rest, err := io.Copy(dst, src)
	total += rest
	closeErr := dst.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(destPath)
		return ClipItem{}, http.StatusInternalServerError, "failed to save file"
	}
	if total == 0 {
		_ = os.Remove(destPath)
		return ClipItem{}, http.StatusBadRequest, "uploaded file is empty"
	}

	mimeType := strings.TrimSpace(headerMime)
	if mimeType == "" {
		mimeType = http.DetectContentType(head)
	}

	item := ClipItem{
		ID:        id,
		Kind:      "file",
		FileURL:   "/uploads/" + storedName,
		FileName:  baseName,
		MimeType:  mimeType,
		Size:      total,
		Device:    device,
		CreatedAt: time.Now(),
	}
	if err := srv.store.Add(item); err != nil {
		_ = os.Remove(destPath)
		return ClipItem{}, http.StatusInternalServerError, "failed to record file item"
	}
	return item, http.StatusCreated, ""
}

func sanitizeExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" || len(ext) > 16 || ext[0] != '.' {
		return ".bin"
	}
	for _, ch := range ext[1:] {
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')) {
			return ".bin"
		}
	}
	return ext
}

func (srv *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing item id")
		return
	}
	ok, err := srv.store.Delete(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete item")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "item not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"deleted": true})
}

func (srv *Server) handleClearItems(w http.ResponseWriter, r *http.Request) {
	if err := srv.store.ClearAll(); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to clear items")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"cleared": true})
}

func (srv *Server) handleUploadServe(w http.ResponseWriter, r *http.Request) {
	name := filepath.Base(r.PathValue("file"))
	if name == "" || name == "." || name == ".." {
		http.NotFound(w, r)
		return
	}
	fullPath := filepath.Join(srv.store.uploadsDir, name)
	ext := strings.ToLower(filepath.Ext(name))
	isRasterImg := ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" || ext == ".bmp"

	// Force download + sandbox for any non-image or explicit ?dl=1 request so active content
	// such as uploaded .html or .svg files cannot execute inline in the browser origin.
	if r.URL.Query().Get("dl") == "1" || !isRasterImg {
		dlName := filepath.Base(strings.TrimSpace(r.URL.Query().Get("name")))
		if dlName == "" || dlName == "." || dlName == ".." {
			dlName = name
		}
		dlName = strings.NewReplacer(`"`, "", "\r", "", "\n", "").Replace(dlName)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, dlName))
		w.Header().Set("Content-Security-Policy", "sandbox")
	}

	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFile(w, r, fullPath)
}

func (srv *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := srv.store.subscribe()
	defer srv.store.unsubscribe(ch)

	fmt.Fprintf(w, "event: connected\ndata: ok\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(25 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			fmt.Fprintf(w, "event: update\ndata: refresh\n\n")
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprintf(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func allowedImageExt(detectedMime, headerMime, origName string) (string, bool) {
	switch detectedMime {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	case "image/bmp":
		return ".bmp", true
	}
	if strings.HasPrefix(headerMime, "image/") {
		switch strings.ToLower(filepath.Ext(origName)) {
		case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp":
			return strings.ToLower(filepath.Ext(origName)), true
		}
	}
	return "", false
}

func detectDevice(ua string) string {
	l := strings.ToLower(ua)
	switch {
	case strings.Contains(l, "curl"), strings.Contains(l, "wget"), strings.Contains(l, "httpie"), strings.Contains(l, "python"), strings.Contains(l, "go-http-client"):
		return "CLI"
	case strings.Contains(l, "iphone"):
		return "iPhone"
	case strings.Contains(l, "ipad"):
		return "iPad"
	case strings.Contains(l, "android"):
		return "Android"
	case strings.Contains(l, "windows"):
		return "Windows"
	case strings.Contains(l, "macintosh"), strings.Contains(l, "mac os"):
		return "macOS"
	case strings.Contains(l, "ubuntu"), strings.Contains(l, "linux"):
		return "Linux"
	default:
		return "Browser"
	}
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%d-%s", time.Now().UnixMilli(), hex.EncodeToString(b[:]))
}

func getLANIPs() []net.IP {
	var ips []net.IP
	ifaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil || ipNet.IP.IsLoopback() {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil {
				continue
			}
			ips = append(ips, v4)
		}
	}
	return ips
}

func getLANURLs(port, scheme string) []string {
	ips := getLANIPs()
	urls := make([]string, 0, len(ips))
	for _, ip := range ips {
		urls = append(urls, fmt.Sprintf("%s://%s:%s", scheme, ip.String(), port))
	}
	return urls
}

func certCoversCurrentLAN(certPath string, lanIPs []net.IP) bool {
	raw, err := os.ReadFile(certPath)
	if err != nil {
		return false
	}
	block, _ := pem.Decode(raw)
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	// Regenerate if expired or within 30 days of expiry.
	if time.Until(cert.NotAfter) < 30*24*time.Hour {
		return false
	}
	for _, ip := range lanIPs {
		found := false
		for _, certIP := range cert.IPAddresses {
			if certIP.Equal(ip) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func ensureSelfSignedCert(certPath, keyPath string) error {
	lanIPs := getLANIPs()
	if _, err := os.Stat(keyPath); err == nil && certCoversCurrentLAN(certPath, lanIPs) {
		return nil
	}

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return fmt.Errorf("generate key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return fmt.Errorf("generate serial: %w", err)
	}

	ipSANs := []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")}
	ipSANs = append(ipSANs, lanIPs...)

	now := time.Now()
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject: pkix.Name{
			CommonName:   "AirClipboard Local",
			Organization: []string{"AirClipboard"},
		},
		NotBefore:             now.Add(-1 * time.Hour),
		NotAfter:              now.Add(365 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           ipSANs,
	}

	derBytes, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return fmt.Errorf("create certificate: %w", err)
	}
	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return fmt.Errorf("marshal private key: %w", err)
	}

	certOut, err := os.OpenFile(certPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("write cert: %w", err)
	}
	if err := pem.Encode(certOut, &pem.Block{Type: "CERTIFICATE", Bytes: derBytes}); err != nil {
		certOut.Close()
		return err
	}
	if err := certOut.Close(); err != nil {
		return err
	}

	keyOut, err := os.OpenFile(keyPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("write key: %w", err)
	}
	if err := pem.Encode(keyOut, &pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes}); err != nil {
		keyOut.Close()
		return err
	}
	return keyOut.Close()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func main() {
	port := flag.String("port", "5003", "HTTP/HTTPS port to listen on")
	dataDir := flag.String("data", "./data", "Directory for storing SQLite DB and uploaded files")
	allowPublic := flag.Bool("allow-public", false, "Allow non-LAN/public IP addresses (disabled by default)")
	maxMB := flag.Int("max-mb", defaultMaxUploadMB, "Max file upload size in MB (0 for unlimited)")
	useTLS := flag.Bool("tls", false, "Enable HTTPS with an auto-generated self-signed TLS certificate")
	certFile := flag.String("cert", "", "Path to TLS certificate PEM (optional)")
	keyFile := flag.String("key", "", "Path to TLS private key PEM (optional)")
	flag.Parse()

	store, err := NewStore(*dataDir)
	if err != nil {
		log.Fatalf("init store: %v", err)
	}
	defer store.Close()

	srv := NewServer(store, *port, *allowPublic)
	if *maxMB <= 0 {
		srv.maxUploadBytes = 0
	} else {
		srv.maxUploadBytes = int64(*maxMB) << 20
	}

	enableTLS := *useTLS || (*certFile != "" && *keyFile != "")
	srv.useTLS = enableTLS

	certPath := *certFile
	keyPath := *keyFile
	if enableTLS && (certPath == "" || keyPath == "") {
		certPath = filepath.Join(*dataDir, "cert.pem")
		keyPath = filepath.Join(*dataDir, "key.pem")
		if err := ensureSelfSignedCert(certPath, keyPath); err != nil {
			log.Fatalf("init TLS certificate: %v", err)
		}
	}

	httpServer := &http.Server{
		Addr:              ":" + *port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		mode := "LAN-only"
		if *allowPublic {
			mode = "All IPs allowed"
		}
		scheme := "http"
		if enableTLS {
			scheme = "https"
		}
		log.Printf("AirClipboard (%s, %s) running on %s://localhost:%s", mode, strings.ToUpper(scheme), scheme, *port)
		for _, u := range getLANURLs(*port, scheme) {
			log.Printf("LAN access URL: %s", u)
		}
		var err error
		if enableTLS {
			err = httpServer.ListenAndServeTLS(certPath, keyPath)
		} else {
			err = httpServer.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	log.Println("Shutting down AirClipboard...")
	_ = httpServer.Close()
}
