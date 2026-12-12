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

func TestFirstPlaybackTracks(t *testing.T) {
	var info StreamInfo
	applyProbeStreams(&info, []probeStreamEntry{
		{CodecType: "video", CodecName: "av1", Profile: "Main", Level: 13, PixFmt: "yuv420p10le", ColorTransfer: "smpte2084", ColorPrimaries: "bt2020"},
		{CodecType: "audio", CodecName: "dts", Channels: 6, SampleRate: "48000", BitRate: "1509000", Profile: "DTS"},
		{CodecType: "audio", CodecName: "aac", Channels: 2, SampleRate: "44100"},
	})
	if info.VideoLevel != 13 || info.VideoProfile != "Main" || info.ColorTransfer != "smpte2084" || info.ColorPrimaries != "bt2020" || info.AudioProfile != "DTS" || info.AudioCodec != "dts" || info.Channels != 6 || info.SampleRate != 48000 || info.AudioBitrate != 1509000 {
		t.Fatalf("unexpected stream metadata: %+v", info)
	}
}

func TestCodecFromRecord(t *testing.T) {
	for _, tc := range []struct{ codec, dump, want string }{
		{"av1", "\n00000000: 810d 4c00 0a0b  ..L...\n", "av01.0.13M.10"},
		{"hevc", "00000000: 0101 6000 0000 9000 0000 0000 3cf0 00fc  ..", "hvc1.1.6.L60.90"},
		{"h264", "00000000: 0142 c00c ffe1 0017 6742  ..", "avc1.42C00C"},
		{"h264", "00000000: 0000 0001  ..", ""},
		{"hevc", "00000000: 0101 6000", ""},
		{"av1", "bad dump", ""},
	} {
		if got := codecFromRecord(tc.codec, tc.dump); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.codec, got, tc.want)
		}
	}
}
