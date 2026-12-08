//go:build integration

package probe

import (
	"context"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
)

func TestExtractSubtitleWindowBounded(t *testing.T) {
	ffmpeg, err := osexec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not available")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "it's a video.mkv")
	captions := filepath.Join(dir, "captions.srt")
	if err := os.WriteFile(captions, []byte("1\n00:00:05,000 --> 00:00:11,500\nselected cue\n\n2\n00:00:14,000 --> 00:00:15,000\nlate cue\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runner := &ffexec.Runner{FFmpegPath: ffmpeg}
	if _, err := runner.RunFFmpeg(ctx, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=128x72:r=10:d=16",
		"-f", "lavfi", "-i", "sine=duration=16", "-i", captions,
		"-map", "0:v", "-map", "1:a", "-map", "2:s",
		"-c:v", "libx264", "-g", "20", "-bf", "3", "-c:a", "ac3", "-c:s", "srt", path); err != nil {
		t.Fatal(err)
	}
	content, err := ExtractSubtitleWindow(ctx, runner, path, 2, 4.25, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "00:00.750 --> 00:07.250") || !strings.Contains(content, "selected cue") || strings.Contains(content, "late cue") {
		t.Fatalf("unexpected window: %s", content)
	}
}
