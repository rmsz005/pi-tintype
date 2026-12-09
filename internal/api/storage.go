package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/rmsz005/pi-tintype/internal/s3"
	"github.com/rmsz005/pi-tintype/internal/sdlog"
)

// unreachable is the Photos page's text when the bucket is down (a 5xx or
// no connection), as in a storage cluster that lost its quorum.
const unreachable = "The photo archive cannot be reached now. Your photos are safe on the Pi; copies resume by themselves."

// bucketError is the text for a failed bucket call: plain words when the
// bucket can't be reached, with the raw error kept as details and in the
// log. Any other error (a 4xx refusal: keys, bucket name; too many to
// delete) stays as it is: it needs a fix or a choice.
func bucketError(err error) string {
	var se *s3.Error
	var ne net.Error
	down := errors.As(err, &se) && se.Status >= 500 || errors.As(err, &ne)
	if !down {
		return err.Error()
	}
	sdlog.Warnf("storage: bucket unreachable: %v", err)
	return unreachable + " Details: " + err.Error()
}

// Copies in S3-compatible storage. Where they go is set on the
// Pi (flags or the service's environment), never through settings: the
// settings have a history, undo and a review dialog, and keys don't belong
// in any of them.

var storageTestMu sync.Mutex // one test at a time

// POST /api/storage/test -> {"steps": [{"name": "write", "ok": true}, ...]}:
// writes, reads back, lists and deletes a small object in the camera's
// folder.
func (s *Server) handleStorageTest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST only"})
		return
	}
	if s.Copies == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no storage is set up on this camera"})
		return
	}
	if !storageTestMu.TryLock() {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "a test is already running"})
		return
	}
	defer storageTestMu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, map[string]any{"steps": s.Copies.Test(ctx)})
}

// GET /api/storage/orphans -> {"names": [...], "inBucket": n}: copies in
// storage of photos no longer on the Pi. POST deletes them (refused when
// they're more than half the bucket's photos) -> {"deleted": n}.
func (s *Server) handleStorageOrphans(w http.ResponseWriter, r *http.Request) {
	if !methods(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	if s.Copies == nil {
		writeError(w, http.StatusNotFound, "copies to storage are off")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	if r.Method == http.MethodGet {
		names, n, err := s.Copies.Orphans(ctx)
		if err != nil {
			writeError(w, http.StatusBadGateway, bucketError(err))
			return
		}
		if names == nil {
			names = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"names": names, "inBucket": n})
		return
	}
	n, err := s.Copies.RemoveOrphans(ctx)
	if err != nil {
		writeError(w, http.StatusConflict, fmt.Sprintf("%s (%d deleted)", bucketError(err), n))
		return
	}
	sdlog.Infof("storage: %d copies of photos no longer on the Pi deleted by %s", n, deviceLabel(r.UserAgent()))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}
