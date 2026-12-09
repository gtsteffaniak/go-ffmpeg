//go:build integration

package probe

import (
	"bytes"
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
	assertSubtitleWindow(t, content)
}

func assertSubtitleWindow(t *testing.T, content string) {
	t.Helper()
	if !strings.Contains(content, "00:00.750 --> 00:07.250") || !strings.Contains(content, "selected cue") || strings.Contains(content, "late cue") {
		t.Fatalf("unexpected window: %s", content)
	}
}

func TestExtractSubtitleWindowNonInterleaved(t *testing.T) {
	ctx, runner, path := subtitleWindowFixture(t, "-g", "200", "-cluster_time_limit", "30000", "-cluster_size_limit", "10000000", "-write_crc32", "0")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The short SRT cues are encoded as BlockGroups with one-byte EBML
	// sizes and track numbers. Move the first complete group just before
	// the second, within the same cluster. Its timestamp is unchanged, but
	// unrelated AV packets now cross the requested end before it is read.
	first := bytes.Index(data, []byte("selected cue")) - 8
	second := bytes.Index(data, []byte("late cue")) - 8
	if first < 0 || second <= first || second+8 > len(data) ||
		data[first] != 0xa0 || data[second] != 0xa0 ||
		data[first+1]&0x80 == 0 || data[second+1]&0x80 == 0 ||
		data[first+2] != 0xa1 || data[second+2] != 0xa1 {
		t.Fatal("unexpected subtitle BlockGroup layout")
	}
	end := first + 2 + int(data[first+1]&0x7f)
	clusterID := []byte{0x1f, 0x43, 0xb6, 0x75}
	if end > second || bytes.LastIndex(data[:first], clusterID) != bytes.LastIndex(data[:second], clusterID) {
		t.Fatal("subtitle blocks are not in the same cluster")
	}
	var reordered []byte
	reordered = append(reordered, data[:first]...)
	reordered = append(reordered, data[end:second]...)
	reordered = append(reordered, data[first:end]...)
	reordered = append(reordered, data[second:]...)
	if err := os.WriteFile(path, reordered, 0o600); err != nil {
		t.Fatal(err)
	}
	// The moved cue now follows AV packets near 14s. For a window
	// ending at 13.5s, a short margin misses it. The default margin
	// recovers it without leaking the 14s cue into the output.
	content, err := ExtractSubtitleWindowWithOptions(ctx, runner, path, 2, 4.25, 9.25, SubtitleWindowOptions{InterleaveMarginSec: 0.1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(content, "selected cue") {
		t.Fatalf("fixture did not exercise the interleave cutoff: %s", content)
	}
	content, err = ExtractSubtitleWindow(ctx, runner, path, 2, 4.25, 9.25)
	if err != nil {
		t.Fatal(err)
	}
	assertSubtitleWindow(t, content)
	content, err = ExtractSubtitleWindowWithOptions(ctx, runner, path, 2, 4.25, 9.25, SubtitleWindowOptions{InterleaveMarginSec: 2})
	if err != nil {
		t.Fatal(err)
	}
	assertSubtitleWindow(t, content)
}

func TestExtractSubtitleWindowSourceClock(t *testing.T) {
	ctx, runner, path := subtitleWindowFixture(t, "-output_ts_offset", "10")
	content, err := ExtractSubtitleWindow(ctx, runner, path, 2, 14.25, 5)
	if err != nil {
		t.Fatal(err)
	}
	assertSubtitleWindow(t, content)
}

func subtitleWindowFixture(t *testing.T, extra ...string) (context.Context, *ffexec.Runner, string) {
	t.Helper()
	ffmpeg, err := osexec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not available")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "source.mkv")
	captions := filepath.Join(dir, "captions.srt")
	if err := os.WriteFile(captions, []byte("1\n00:00:05,000 --> 00:00:11,500\nselected cue\n\n2\n00:00:14,000 --> 00:00:15,000\nlate cue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	runner := &ffexec.Runner{FFmpegPath: ffmpeg}
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=s=128x72:r=10:d=16",
		"-f", "lavfi", "-i", "sine=duration=16", "-i", captions,
		"-map", "0:v", "-map", "1:a", "-map", "2:s",
		"-c:v", "libx264", "-g", "20", "-bf", "3", "-c:a", "ac3", "-c:s", "srt"}
	args = append(args, extra...)
	args = append(args, path)
	if _, err := runner.RunFFmpeg(ctx, args...); err != nil {
		t.Fatal(err)
	}
	return ctx, runner, path
}

func TestExtractSubtitleWindowSparse(t *testing.T) {
	ffmpeg, err := osexec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not available")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "sparse.mkv")
	captions := filepath.Join(dir, "captions.srt")
	if err := os.WriteFile(captions, []byte("1\n00:00:01,000 --> 00:00:01,500\nfirst cue\n\n2\n00:01:59,000 --> 00:01:59,500\nlast cue\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runner := &ffexec.Runner{FFmpegPath: ffmpeg}
	if _, err := runner.RunFFmpeg(ctx, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=128x72:r=5:d=120",
		"-i", captions, "-map", "0:v", "-map", "1:s",
		"-c:v", "libx264", "-g", "10", "-c:s", "srt", path); err != nil {
		t.Fatal(err)
	}
	content, err := ExtractSubtitleWindow(ctx, runner, path, 1, 2, 12)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(content) != "WEBVTT" {
		t.Fatalf("expected an empty subtitle window: %s", content)
	}
	content, err = ExtractSubtitleWindow(ctx, runner, path, 1, 118, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "00:01.000 --> 00:01.500") || !strings.Contains(content, "last cue") || strings.Contains(content, "first cue") {
		t.Fatalf("unexpected final subtitle window: %s", content)
	}
}
