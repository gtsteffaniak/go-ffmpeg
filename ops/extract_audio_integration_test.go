package ops_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/ops"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// makeToneVideo creates a 2s clip with a 440Hz tone (video + AAC audio).
func makeToneVideo(t *testing.T, dir string) string {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	out := filepath.Join(dir, "src.mp4")
	cmd := exec.Command(ff, "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc=duration=2:size=320x240:rate=10",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", out)
	if berr := cmd.Run(); berr != nil {
		t.Skipf("cannot synthesize fixture (libx264 unavailable?): %v", berr)
	}
	return out
}

func testRunner(t *testing.T) *ffexec.Runner {
	t.Helper()
	ff := os.Getenv("GOFFMPEG_FFMPEG_PATH")
	if ff == "" {
		var err error
		ff, err = exec.LookPath("ffmpeg")
		if err != nil {
			t.Skip("ffmpeg not installed")
		}
	}
	fp := os.Getenv("GOFFMPEG_FFPROBE_PATH")
	if fp == "" {
		var err error
		fp, err = exec.LookPath("ffprobe")
		if err != nil {
			t.Skip("ffprobe not installed")
		}
	}
	return &ffexec.Runner{FFmpegPath: ff, FFprobePath: fp, ProtocolWhitelist: "file,pipe,http,https,tcp,tls,crypto"}
}

func TestExtractAudioIntegrationCopyAndMP3(t *testing.T) {
	runner := testRunner(t)
	src := makeToneVideo(t, t.TempDir())

	// Copy: AAC source -> .m4a must stream-copy.
	m4a := filepath.Join(t.TempDir(), "audio.m4a")
	plan, err := ops.ExtractAudio(context.Background(), runner, nil, ops.ExtractAudioOptions{
		Input:      ops.InputSource{URL: src, StreamType: probe.StreamFile},
		OutputPath: m4a,
	})
	if err != nil {
		t.Fatalf("ExtractAudio copy: %v", err)
	}
	if plan.Action != ops.ExtractAudioActionCopy {
		t.Fatalf("expected copy plan, got %+v", plan)
	}
	info, perr := probe.ProbeStream(context.Background(), runner, probe.ProbeStreamOptions{URL: m4a, StreamType: probe.StreamFile})
	if perr != nil || !info.HasAudio || info.AudioCodec != "aac" || info.HasVideo {
		t.Fatalf("m4a probe = %+v err=%v", info, perr)
	}

	// Transcode: -> .mp3 at 96k must re-encode via libmp3lame.
	mp3 := filepath.Join(t.TempDir(), "audio.mp3")
	plan, err = ops.ExtractAudio(context.Background(), runner, nil, ops.ExtractAudioOptions{
		Input:       ops.InputSource{URL: src, StreamType: probe.StreamFile},
		OutputPath:  mp3,
		BitrateKbps: 96,
	})
	if err != nil {
		t.Fatalf("ExtractAudio mp3: %v", err)
	}
	if plan.Action != ops.ExtractAudioActionTranscode || plan.Encoder != "libmp3lame" {
		t.Fatalf("expected libmp3lame transcode plan, got %+v", plan)
	}
	info, perr = probe.ProbeStream(context.Background(), runner, probe.ProbeStreamOptions{URL: mp3, StreamType: probe.StreamFile})
	if perr != nil || info.AudioCodec != "mp3" {
		t.Fatalf("mp3 probe = %+v err=%v", info, perr)
	}
	if st, _ := os.Stat(mp3); st == nil || st.Size() == 0 {
		t.Fatal("mp3 output empty")
	}
}

func TestProbeHTTPHeadersIntegration(t *testing.T) {
	// Header plumbing end-to-end against a UA-gated local server: without
	// the right User-Agent the playlist fetch is rejected by the handler;
	// with headers via ProbeStreamOptions it must succeed. (Skip-safe if
	// the environment lacks loopback HTTP.)
	runner := testRunner(t)
	src := makeToneVideo(t, t.TempDir())
	dir := filepath.Dir(src)

	srv := gatedToneServer(t, src, dir)
	defer srv.Close()

	// Wrong UA: gated handler returns 403 for the media file.
	_, err := probe.ProbeStream(context.Background(), runner, probe.ProbeStreamOptions{
		URL: srv.URL + "/src.mp4", StreamType: probe.StreamHTTP, UserAgent: "WrongAgent/0",
	})
	if err == nil {
		t.Fatal("probe with wrong UA must fail against UA-gated server")
	}
	// Right UA + Referer header: must probe as AAC audio.
	info, err := probe.ProbeStream(context.Background(), runner, probe.ProbeStreamOptions{
		URL: srv.URL + "/src.mp4", StreamType: probe.StreamHTTP,
		UserAgent: "GoodAgent/1.0",
		Headers:   map[string]string{"Referer": "https://example.com/page"},
	})
	if err != nil {
		t.Fatalf("probe with headers: %v", err)
	}
	if !info.HasAudio || !strings.EqualFold(info.AudioCodec, "aac") {
		t.Fatalf("unexpected probe: %+v", info)
	}
}
