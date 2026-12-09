package ops_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gtsteffaniak/go-ffmpeg/ops"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// gatedToneServer serves target file only when UA == GoodAgent/1.0 and a
// Referer header is present; otherwise 403. Used by header integration tests.
func gatedToneServer(t *testing.T, filePath, _ string) *httptest.Server {
	t.Helper()
	data, err := os.ReadFile(filePath)
	if err != nil {
		t.Skipf("read fixture: %v", err)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != "GoodAgent/1.0" || r.Header.Get("Referer") == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		_, _ = w.Write(data)
	}))
}

// TestDownloadHLSIntegrationRoundTrip generates a real 3-segment HLS VOD
// with ffmpeg, serves it locally, downloads via DownloadHLS, and verifies
// the joined output probes correctly.
func TestDownloadHLSIntegrationRoundTrip(t *testing.T) {
	runner := testRunner(t)
	_ = runner
	src := makeToneVideo(t, t.TempDir())
	hlsDir := t.TempDir()

	ff, _ := exec.LookPath("ffmpeg")
	playlist := filepath.Join(hlsDir, "media.m3u8")
	cmd := exec.Command(ff, "-y", "-v", "error", "-i", src,
		"-c", "copy", "-f", "hls", "-hls_time", "1", "-hls_segment_filename", filepath.Join(hlsDir, "media_%03d.ts"), playlist)
	if berr := cmd.Run(); berr != nil {
		t.Skipf("cannot generate HLS fixture: %v", berr)
	}

	srv := httptest.NewServer(http.FileServer(http.Dir(hlsDir)))
	defer srv.Close()

	out := filepath.Join(t.TempDir(), "joined.m4a")
	progress := 0
	res, err := ops.DownloadHLS(context.Background(), runner, nil, ops.DownloadHLSOptions{
		PlaylistURL: srv.URL + "/media.m3u8",
		OutputPath:  out,
		HTTPClient:  srv.Client(),
		OnProgress: func(done, total int) {
			progress = done
			_ = total
		},
	})
	if err != nil {
		t.Fatalf("DownloadHLS: %v", err)
	}
	if res.Segments == 0 {
		t.Fatal("expected at least one segment")
	}
	if progress != res.Segments {
		t.Fatalf("progress %d != segments %d", progress, res.Segments)
	}
	info, perr := probe.ProbeStream(context.Background(), runner, probe.ProbeStreamOptions{URL: out, StreamType: probe.StreamFile})
	if perr != nil || !info.HasAudio {
		t.Fatalf("joined probe = %+v err=%v", info, perr)
	}
	if info.Duration < 1.5 {
		t.Fatalf("joined duration %.2f too short (want ~2s)", info.Duration)
	}
	// Work dir must be cleaned on success (owned temp).
	if res.WorkDir != "" {
		if _, serr := os.Stat(res.WorkDir); !os.IsNotExist(serr) {
			t.Fatalf("owned work dir should be removed, still present: %s", res.WorkDir)
		}
	}
	fmt.Println("segments:", res.Segments, "duration:", res.TotalDuration, "plan:", res.Concat.String())
	if !strings.Contains(res.Concat.String(), "action=") {
		t.Fatal("concat plan string malformed")
	}
}
