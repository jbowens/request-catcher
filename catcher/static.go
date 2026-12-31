package catcher

import (
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// serveStatic serves the file at name. If the client accepts gzip and
// there's an up-to-date precompressed copy at gzName, it serves that instead.
// The copies are created by frontend/build.sh.
func serveStatic(w http.ResponseWriter, r *http.Request, name, gzName string) {
	w.Header().Add("Vary", "Accept-Encoding")
	if acceptsGzip(r) && serveGzipped(w, r, name, gzName) {
		return
	}
	http.ServeFile(w, r, name)
}

// staticDir is like http.FileServer(http.Dir(dir)), but prefers precompressed
// .gz copies of files when the client accepts them.
func staticDir(dir string) http.Handler {
	files := http.FileServer(http.Dir(dir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Accept-Encoding")
		// Cleaning a rooted path removes any ".." elements.
		name := filepath.Join(dir, filepath.FromSlash(path.Clean("/"+r.URL.Path)))
		if acceptsGzip(r) && serveGzipped(w, r, name, name+".gz") {
			return
		}
		files.ServeHTTP(w, r)
	})
}

// serveGzipped responds with gzName as the gzip encoding of name. It returns
// false without responding if gzName is missing or older than name.
func serveGzipped(w http.ResponseWriter, r *http.Request, name, gzName string) bool {
	gz, err := os.Open(gzName)
	if err != nil {
		return false
	}
	defer gz.Close()
	gzInfo, err := gz.Stat()
	if err != nil || !gzInfo.Mode().IsRegular() {
		return false
	}
	orig, err := os.Open(name)
	if err != nil {
		return false
	}
	defer orig.Close()
	origInfo, err := orig.Stat()
	if err != nil || !origInfo.Mode().IsRegular() {
		return false
	}
	// Copying files can drop sub-second precision from their timestamps.
	if gzInfo.ModTime().Unix() < origInfo.ModTime().Unix() {
		return false
	}

	// The type must describe the original file, not the gzipped bytes.
	contentType := mime.TypeByExtension(filepath.Ext(name))
	if contentType == "" {
		buf := make([]byte, 512)
		n, _ := io.ReadFull(orig, buf)
		contentType = http.DetectContentType(buf[:n])
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Encoding", "gzip")
	http.ServeContent(w, r, name, origInfo.ModTime(), gz)
	return true
}

func acceptsGzip(r *http.Request) bool {
	for _, enc := range strings.Split(strings.Join(r.Header.Values("Accept-Encoding"), ","), ",") {
		coding, params, _ := strings.Cut(enc, ";")
		if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			continue
		}
		// "gzip;q=0" means gzip is explicitly not acceptable.
		if q, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(params)), "q="); ok {
			v, err := strconv.ParseFloat(strings.TrimSpace(q), 64)
			return err == nil && v > 0
		}
		return true
	}
	return false
}
