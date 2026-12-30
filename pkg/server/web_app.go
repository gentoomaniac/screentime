package server

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// staticFS holds what makes the web page an installable app and what it looks like: the manifest,
// the icons, the service worker, the scripts, the theme and the vendored Beer CSS.
//
//go:embed static
var staticFS embed.FS

// staticTypes are the content types by file extension; they are set by hand because the system's
// MIME table may not know .webmanifest. Other files are not served.
var staticTypes = map[string]string{
	".webmanifest": "application/manifest+json",
	".js":          "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".txt":         "text/plain; charset=utf-8",
}

// registerStatic mounts the app files. They are public: the browser fetches the manifest and the
// service worker without the session, and they hold nothing private. The service worker is
// served from the root so that its scope is the whole site.
func registerStatic(mux *http.ServeMux) {
	mux.HandleFunc("GET /manifest.webmanifest", serveStatic("manifest.webmanifest"))
	mux.HandleFunc("GET /sw.js", serveStatic("sw.js"))
	mux.HandleFunc("GET /static/{name...}", func(rw http.ResponseWriter, r *http.Request) {
		serveStatic(r.PathValue("name"))(rw, r)
	})
}

func serveStatic(name string) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		contentType, known := staticTypes[path.Ext(name)]
		if !known || !fs.ValidPath(name) {
			http.NotFound(rw, r)
			return
		}
		content, err := staticFS.ReadFile(path.Join("static", name))
		if err != nil {
			http.NotFound(rw, r)
			return
		}
		// A vendored library has its version in its path, so a new version is a new address and
		// the old one never changes. The other files are revalidated, so that a new service
		// worker is picked up at once.
		if strings.HasPrefix(name, "vendor/") {
			rw.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			rw.Header().Set("Cache-Control", "no-cache")
		}
		rw.Header().Set("Content-Type", contentType)
		rw.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = rw.Write(content)
	}
}
