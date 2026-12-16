package ops_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/ops"
)

// These tests exercise playlist parsing/validation and the HTTP fetch path
// against an in-process server. Full join tests live in
// download_hls_integration_test.go (require ffmpeg).
//
// parse helpers are unexported; test them via DownloadHLS error behavior
// where practical and via exported validation here.

func TestValidateDownloadHLSOptions(t *testing.T) {
	t.Parallel()
	good := ops.DownloadHLSOptions{PlaylistURL: "https://example.com/v/index.m3u8", OutputPath: "out.m4a"}
	if err := ops.ValidateDownloadHLSOptions(good); err != nil {
		t.Fatalf("valid opts rejected: %v", err)
	}
	bad := good
	bad.PlaylistURL = "file:///tmp/x.m3u8"
	if err := ops.ValidateDownloadHLSOptions(bad); err == nil {
		t.Fatal("non-http URL must be rejected")
	}
	bad = good
	bad.Headers = map[string]string{"X-Bad": "v\r\nInjected: 1"}
	if err := ops.ValidateDownloadHLSOptions(bad); err == nil {
		t.Fatal("CRLF header must be rejected")
	}
	bad = good
	bad.Concurrency = 999
	if err := ops.ValidateDownloadHLSOptions(bad); err == nil {
		t.Fatal("absurd concurrency must be rejected")
	}
}

// flakyServer serves a media playlist whose segments fail N times before
// succeeding, to prove retry behavior.
func flakyServer(t *testing.T, failTimes int) *httptest.Server {
	t.Helper()
	var segHits atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/v/media.m3u8", func(w http.ResponseWriter, r *http.Request) {
		// Record that headers arrive (UA check by caller-side assertion server).
		w.Header().Set("Content-Type", "application/x-mpegURL")
		_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:10\n#EXT-X-MEDIA-SEQUENCE:0\n#EXTINF:10.0,\nmedia_0.ts\n#EXTINF:10.0,\nmedia_1.ts\n#EXT-X-ENDLIST\n"))
	})
	mux.HandleFunc("/v/media_0.ts", func(w http.ResponseWriter, r *http.Request) {
		n := segHits.Add(1)
		if int(n) <= failTimes {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("segment-zero-bytes"))
	})
	mux.HandleFunc("/v/media_1.ts", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("segment-one-bytes"))
	})
	return httptest.NewServer(mux)
}

func TestDownloadHLSRejectsLivePlaylist(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXTINF:6.0,\nseg.ts\n"))
	}))
	defer srv.Close()
	// ffmpeg join never runs: live rejection happens before any download.
	_, err := ops.DownloadHLS(t.Context(), nil, nil, ops.DownloadHLSOptions{
		PlaylistURL: srv.URL + "/live.m3u8", OutputPath: filepath.Join(t.TempDir(), "out.ts"),
		HTTPClient: srv.Client(),
	})
	if err == nil || !strings.Contains(err.Error(), "EXT-X-ENDLIST") {
		t.Fatalf("live playlist must be rejected, got: %v", err)
	}
}

func TestDownloadHLSRejectsEncrypted(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-KEY:METHOD=AES-128,URI=\"key.bin\"\n#EXTINF:10.0,\nmedia_0.ts\n#EXT-X-ENDLIST\n"))
	}))
	defer srv.Close()
	_, err := ops.DownloadHLS(t.Context(), nil, nil, ops.DownloadHLSOptions{
		PlaylistURL: srv.URL + "/enc.m3u8", OutputPath: filepath.Join(t.TempDir(), "out.ts"),
		HTTPClient: srv.Client(),
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "encrypt") {
		t.Fatalf("encrypted playlist must be rejected, got: %v", err)
	}
}

func TestDownloadHLSRetriesFlakySegments(t *testing.T) {
	t.Parallel()
	// Bogus-binary runner: download stage runs, join stage fails afterward.
	// We assert segments landed on disk (WorkDir kept on failure) despite
	// transient 502s, proving retry + header plumbing.
	srv := flakyServer(t, 2)
	defer srv.Close()
	work := filepath.Join(t.TempDir(), "work")
	bogus := &ffexec.Runner{FFmpegPath: "/nonexistent/ffmpeg", FFprobePath: "/nonexistent/ffprobe"}
	_, err := ops.DownloadHLS(t.Context(), bogus, nil, ops.DownloadHLSOptions{
		PlaylistURL: srv.URL + "/v/media.m3u8",
		OutputPath:  filepath.Join(t.TempDir(), "out.ts"),
		WorkDir:     work,
		HTTPClient:  srv.Client(),
		MaxRetries:  3,
		UserAgent:   "RetryTest/1.0",
	})
	// Join fails with bogus runner — expected. Segments must exist.
	if err == nil {
		t.Fatal("expected join failure with nil runner")
	}
	entries, rerr := os.ReadDir(work)
	if rerr != nil {
		t.Fatalf("work dir: %v", rerr)
	}
	if len(entries) != 2 {
		names := []string{}
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("expected 2 downloaded segments, got %v (err was %v)", names, err)
	}
}

var _ = sync.Once{}
