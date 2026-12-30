package server

import (
	"embed"
	"net/http"
	"path"
)

// staticFS holds what makes the web page an installable app: the manifest, the icons, the
// service worker and the script that turns on push.
//
//go:embed static
var staticFS embed.FS

// staticTypes are the files served and their content types; the type is set by hand because
// the system's MIME table may not know .webmanifest.
var staticTypes = map[string]string{
	"manifest.webmanifest":  "application/manifest+json",
	"sw.js":                 "text/javascript; charset=utf-8",
	"push.js":               "text/javascript; charset=utf-8",
	"icon-192.png":          "image/png",
	"icon-512.png":          "image/png",
	"icon-maskable-512.png": "image/png",
	"apple-touch-icon.png":  "image/png",
}

// registerStatic mounts the app files. They are public: the browser fetches the manifest and the
// service worker without the session, and they hold nothing private. The service worker is
// served from the root so that its scope is the whole site.
func registerStatic(mux *http.ServeMux) {
	mux.HandleFunc("GET /manifest.webmanifest", serveStatic("manifest.webmanifest"))
	mux.HandleFunc("GET /sw.js", serveStatic("sw.js"))
	mux.HandleFunc("GET /static/{name}", func(rw http.ResponseWriter, r *http.Request) {
		serveStatic(r.PathValue("name"))(rw, r)
	})
}

func serveStatic(name string) http.HandlerFunc {
	return func(rw http.ResponseWriter, r *http.Request) {
		contentType, known := staticTypes[name]
		if !known {
			http.NotFound(rw, r)
			return
		}
		content, err := staticFS.ReadFile(path.Join("static", name))
		if err != nil {
			http.NotFound(rw, r)
			return
		}
		// no-cache: the browser revalidates, so a new service worker is picked up at once.
		rw.Header().Set("Cache-Control", "no-cache")
		rw.Header().Set("Content-Type", contentType)
		_, _ = rw.Write(content)
	}
}
