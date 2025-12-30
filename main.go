package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	MAX_UPLOAD_SIZE = 20 << 20 // 20 MB
	UPLOAD_DIR      = "./uploads"
)

var API_KEY string
var PORT string

func init() {
	API_KEY = os.Getenv("API_KEY")
	if API_KEY == "" {
		API_KEY = "default-dev-key-change-me"
		fmt.Println("⚠️  Warning: Using default API key. Set API_KEY env variable!")
	}

	PORT = os.Getenv("PORT")
	if PORT == "" {
		PORT = "7860"
	}
}

func apiKeyMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			apiKey = r.URL.Query().Get("api_key")
		}

		if apiKey != API_KEY {
			w.Header().Set("Content-Type", "application/json")
			http.Error(w, `{"error":"Unauthorized - Invalid API Key"}`, http.StatusUnauthorized)
			return
		}

		next(w, r)
	}
}

func generateFilename(originalName string) string {
	ext := filepath.Ext(originalName)
	hash := sha256.Sum256([]byte(originalName + time.Now().String()))
	return hex.EncodeToString(hash[:])[:16] + ext
}

func uploadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Content-Type", "application/json")
		http.Error(w, `{"error":"Method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MAX_UPLOAD_SIZE)
	if err := r.ParseMultipartForm(MAX_UPLOAD_SIZE); err != nil {
		w.Header().Set("Content-Type", "application/json")
		http.Error(w, `{"error":"File too large (max 20MB)"}`, http.StatusBadRequest)
		return
	}

	file, handler, err := r.FormFile("file")
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		http.Error(w, `{"error":"No file uploaded"}`, http.StatusBadRequest)
		return
	}
	defer file.Close()

	newFilename := generateFilename(handler.Filename)
	savePath := filepath.Join(UPLOAD_DIR, newFilename)
	
	out, err := os.Create(savePath)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		http.Error(w, `{"error":"Failed to save file"}`, http.StatusInternalServerError)
		return
	}
	defer out.Close()

	written, err := io.Copy(out, file)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		http.Error(w, `{"error":"Failed to write file"}`, http.StatusInternalServerError)
		return
	}

	scheme := "https"
	if r.TLS == nil {
		scheme = "http"
	}
	host := r.Host
	fileURL := fmt.Sprintf("%s://%s/files/%s", scheme, host, newFilename)

	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"success":true,"filename":"%s","url":"%s","size":%d}`, newFilename, fileURL, written)
}

func getMimeType(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	
	mimeTypes := map[string]string{
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".png":  "image/png",
		".gif":  "image/gif",
		".webp": "image/webp",
		".svg":  "image/svg+xml",
		".ico":  "image/x-icon",
		".mp4":  "video/mp4",
		".webm": "video/webm",
		".avi":  "video/x-msvideo",
		".mov":  "video/quicktime",
		".mkv":  "video/x-matroska",
		".mp3":  "audio/mpeg",
		".wav":  "audio/wav",
		".ogg":  "audio/ogg",
		".pdf":  "application/pdf",
		".zip":  "application/zip",
		".txt":  "text/plain",
		".json": "application/json",
		".xml":  "application/xml",
	}

	if mime, exists := mimeTypes[ext]; exists {
		return mime
	}
	return "application/octet-stream"
}

func filesHandler(w http.ResponseWriter, r *http.Request) {
	filename := strings.TrimPrefix(r.URL.Path, "/files/")
	if filename == "" || filename == "/files/" {
		http.Error(w, "Missing filename", http.StatusBadRequest)
		return
	}

	filename = filepath.Base(filename)
	filePath := filepath.Join(UPLOAD_DIR, filename)

	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	
	file, err := os.Open(filePath)
	if err != nil {
		http.Error(w, "Failed to open file", http.StatusInternalServerError)
		return
	}
	defer file.Close()

	stat, _ := file.Stat()
	fileSize := stat.Size()

	mimeType := getMimeType(filename)

	w.Header().Set("Content-Type", mimeType)
	w.Header().Set("Cache-Control", "public, max-age=31536000")
	w.Header().Set("Accept-Ranges", "bytes")

	rangeHeader := r.Header.Get("Range")
	
	if rangeHeader == "" {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", fileSize))
		io.Copy(w, file)
		return
	}

	var start, end int64
	fmt.Sscanf(rangeHeader, "bytes=%d-%d", &start, &end)

	if end == 0 || end >= fileSize {
		end = fileSize - 1
	}

	contentLength := end - start + 1

	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, fileSize))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", contentLength))
	w.WriteHeader(http.StatusPartialContent)

	file.Seek(start, 0)
	io.CopyN(w, file, contentLength)
}

func main() {
	os.MkdirAll(UPLOAD_DIR, 0755)

	http.HandleFunc("/upload", apiKeyMiddleware(uploadHandler))
	http.HandleFunc("/files/", filesHandler) 

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok","service":"file-uploader","version":"1.0"}`))
	})

	fmt.Println("🚀 Server running on port", PORT)
	fmt.Println("📁 Upload dir:", UPLOAD_DIR)
	fmt.Println("🔑 API Key:", API_KEY)
	fmt.Println()
	fmt.Println("📤 Upload: POST /upload (with X-API-Key header)")
	fmt.Println("📥 Download: GET /files/{filename}")
	
	http.ListenAndServe(":"+PORT, nil)
}