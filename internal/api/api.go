// Package api is tintype's HTTP interface: the dashboard's JSON API, photo
// files and the dashboard page itself. It is the only package that knows
// about HTTP; the work is done by the packages it is given.
package api

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/dashboards"
	"github.com/rmsz005/pi-tintype/internal/health"
	"github.com/rmsz005/pi-tintype/internal/hook"
	"github.com/rmsz005/pi-tintype/internal/moves"
	"github.com/rmsz005/pi-tintype/internal/ocellus"
	"github.com/rmsz005/pi-tintype/internal/photos"
	"github.com/rmsz005/pi-tintype/internal/presets"
	"github.com/rmsz005/pi-tintype/internal/settings"
	"github.com/rmsz005/pi-tintype/internal/storage"
	"github.com/rmsz005/pi-tintype/internal/timelapse"
)

// Camera is what the API needs from the camera.
type Camera interface {
	Model() string
	HasAutofocus() bool
	Status() (map[string]string, error)
	FrameSize() (w, h int)
	FocusLimits() ocellus.FocusLimits
	Ocellus() ocellus.Info
	Focus() (ocellus.FocusReading, settings.Spot, error)
	AutofocusScan() error
}

// Deps are the parts the API serves.
type Deps struct {
	Version    string // tintype's version
	ArchiveURL string // a viewer of the photos' archive, {from} and {to} = photo names ("" = none; RFD 0013)
	Settings   *settings.Store
	Camera     Camera
	Photos     *photos.Library
	Capture    func(source string) (photos.Photo, error) // take a photo into the library
	Timelapse  interface{ State() timelapse.State }
	Dashboards *dashboards.Registry
	Web        fs.FS             // the dashboard's static files
	LiveMP4    http.HandlerFunc  // live video as fragmented MP4 (nil: not offered)
	Presets    *presets.Previews // preset looks and their preview photos
	TLS        HTTPS             // the HTTPS side (nil: HTTPS off)
	HTTPSPort  int
	HTTPPort   int               // the plain-HTTP port, for a device that turns HTTPS off
	Copies     *storage.Uploader // copies to S3 storage (nil: none, RFD 0010)
	Keep       *storage.Expiry   // removes old photos from the camera (nil: never, RFD 0017)
	Hook       *hook.Hook        // called before photos (nil: none, RFD 0011)
	Health     *health.Checker   // the camera's health
	Moves      *moves.Store      // the move markers (nil: none kept, RFD 0015)
	Guard      Guard             // the Host and cross-origin checks, and the login token
}

type Server struct {
	Deps
	page *staticFiles

	guardOnce sync.Once
	guard     *guard // built by the first Handler()

	stateMu  sync.Mutex
	stateAt  time.Time
	stateRaw []byte
}

func New(d Deps) (*Server, error) {
	page, err := loadStatic(d.Web)
	if err != nil {
		return nil, err
	}
	return &Server{Deps: d, page: page}, nil
}

// Handler routes every request.
func (s *Server) Handler() http.Handler {
	// One guard for the HTTP and HTTPS sides: one count, one Tailscale
	// lookup, one count of wrong tokens.
	s.guardOnce.Do(func() {
		s.guard = newGuard(s.Guard, func() []string {
			if s.TLS == nil {
				return nil
			}
			return s.TLS.OwnNames()
		})
		go s.guard.watchTailscale()
	})
	mux := http.NewServeMux()
	mux.HandleFunc("/api/state", s.handleState)
	mux.HandleFunc("/api/settings", s.handleSettings)
	mux.HandleFunc("/api/settings/reset", s.handleReset)
	mux.HandleFunc("/api/settings/undo", s.handleUndo)
	mux.HandleFunc("/api/photo", s.handlePhoto)
	mux.HandleFunc("/api/lock", s.handleLock)
	mux.HandleFunc("/api/focus", s.handleFocus)
	mux.HandleFunc("/api/focus.jpg", s.handleFocusImage)
	mux.HandleFunc("/api/focus-overview.jpg", s.handleFocusImage)
	mux.HandleFunc("/api/autofocus", s.handleAutofocus)
	mux.HandleFunc("/api/photos", s.handlePhotoList)
	mux.HandleFunc("/api/photos/batch", s.handlePhotoBatch)
	mux.HandleFunc("/api/photos/", s.handlePhotoOne)
	mux.HandleFunc("/photos/", s.handlePhotoFile)
	mux.Handle("/photos", s.page) // the Photos tab (/photos/ is files, and days)
	mux.HandleFunc("/api/timelapse", s.handleTimelapse)
	mux.HandleFunc("/api/moves", s.handleMoves)
	mux.HandleFunc("/api/moves/", s.handleMoveOne)
	mux.HandleFunc("/api/https", s.handleHTTPS)
	mux.HandleFunc("/api/storage/test", s.handleStorageTest)
	mux.HandleFunc("/api/storage/orphans", s.handleStorageOrphans)
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/tls/", s.handleCA)
	mux.HandleFunc("/api/dashboards", s.handleDashboards)
	mux.HandleFunc("/api/dashboards/stop", s.handleDashboardsStop)
	mux.HandleFunc("/api/presets", s.handlePresets)
	mux.HandleFunc("/api/presets/preview", s.handlePresetsPreview)
	mux.HandleFunc("/api/presets/preview/", s.handlePresetImage)
	if s.LiveMP4 != nil {
		mux.HandleFunc("/api/live.mp4", s.LiveMP4)
	}
	mux.HandleFunc("/login", s.handleLogin)
	mux.HandleFunc("/logout", s.handleLogout)
	mux.Handle("/", s.page)
	return s.guard.wrap(s.trackDashboards(mux))
}

// ListenAndServe serves on addr, with timeouts so stalled clients on a weak
// Wi-Fi link can't pile up connections.
func (s *Server) ListenAndServe(addr string) error {
	return s.httpServer(addr).ListenAndServe()
}

func (s *Server) httpServer(addr string) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      120 * time.Second, // a 2 MB photo over a slow link
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// writeJSONGz writes v as JSON, gzipped when the client accepts it and the body is large.
func writeJSONGz(w http.ResponseWriter, r *http.Request, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json")
	if len(b) > 1024 && acceptsGzip(r) {
		w.Header().Set("Content-Encoding", "gzip")
		w.Write(gz(b))
		return
	}
	w.Write(b)
}

func acceptsGzip(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	zw.Write(b)
	zw.Close()
	return buf.Bytes()
}

// methods answers 405 unless the request uses one of the allowed methods.
func methods(w http.ResponseWriter, r *http.Request, allowed ...string) bool {
	for _, m := range allowed {
		if r.Method == m {
			return true
		}
	}
	w.WriteHeader(http.StatusMethodNotAllowed)
	return false
}
