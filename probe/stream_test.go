package probe

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
)

func TestApplyProbeStreamsUsesFirstMappedStreams(t *testing.T) {
	t.Parallel()

	info := StreamInfo{}
	applyProbeStreams(&info, []probeStreamEntry{
		{CodecType: "video", CodecName: "h264", Width: 1920, Height: 1080, BitRate: "5000000"},
		{CodecType: "audio", CodecName: "eac3"},
		{CodecType: "audio", CodecName: "aac"},
		{CodecType: "video", CodecName: "mpeg2video", Width: 720, Height: 480},
	})

	if !info.HasVideo || info.VideoCodec != "h264" {
		t.Fatalf("video = %+v, want h264", info)
	}
	if info.Width != 1920 || info.Height != 1080 {
		t.Fatalf("dimensions = %dx%d, want 1920x1080", info.Width, info.Height)
	}
	if info.VideoBitrate != 5000000 {
		t.Fatalf("video bitrate = %d, want 5000000", info.VideoBitrate)
	}
	if !info.HasAudio || info.AudioCodec != "eac3" {
		t.Fatalf("audio codec = %q, want eac3", info.AudioCodec)
	}
}

func TestExtractSubtitleWindowRejectsInvalidMargin(t *testing.T) {
	t.Parallel()
	for _, margin := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1), math.MaxFloat64} {
		_, err := ExtractSubtitleWindowWithOptions(context.Background(), nil, "unused.mkv", 0, 0, math.MaxFloat64, SubtitleWindowOptions{InterleaveMarginSec: margin})
		if err == nil {
			t.Fatalf("accepted invalid or overflowing margin %v", margin)
		}
	}
}

// Inspect the actual manifest and argv passed to the runner. This ensures
// that even an empty or sparse subtitle window has a demuxer-wide outpoint
// and that the margin never enlarges the output interval.
func TestExtractSubtitleWindowReadBound(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "ffmpeg")
	script := "#!/bin/sh\nwhile [ \"$#\" -gt 0 ]; do\n  case \"$1\" in\n    -i) shift; cat \"$1\" ;;\n    -t) shift; printf 'output duration %s\\n' \"$1\" ;;\n  esac\n  shift\ndone\n"
	if err := os.WriteFile(fake, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	runner := &ffexec.Runner{FFmpegPath: fake}
	for _, tc := range []struct {
		margin   float64
		outpoint string
	}{
		{0, "133.000000"},
		{0.25, "132.250000"},
		{2, "134.000000"},
	} {
		content, err := ExtractSubtitleWindowWithOptions(context.Background(), runner, filepath.Join(dir, "source.mkv"), 2, 120, 12, SubtitleWindowOptions{InterleaveMarginSec: tc.margin})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(content, "inpoint 120.000000\noutpoint "+tc.outpoint+"\n") || !strings.Contains(content, "output duration 12.000000\n") {
			t.Fatalf("margin %v: unexpected manifest or output limit: %s", tc.margin, content)
		}
	}
}
