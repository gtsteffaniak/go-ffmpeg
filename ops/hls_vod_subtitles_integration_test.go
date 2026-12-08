//go:build integration

package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

func TestHLSVODExtractsSelectedSubtitlesAlongsideAV(t *testing.T) {
	ffmpeg, ffprobe := integrationFFmpegPaths(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "source.mkv")
	captions := filepath.Join(dir, "captions.srt")
	if err := os.WriteFile(captions, []byte("1\n00:00:05,000 --> 00:00:11,500\nselected cue\n\n2\n00:00:14,000 --> 00:00:15,000\nlate cue\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runner := &ffexec.Runner{FFmpegPath: ffmpeg, FFprobePath: ffprobe}
	if _, err := runner.RunFFmpeg(ctx, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=128x72:r=10:d=16",
		"-f", "lavfi", "-i", "sine=duration=16", "-i", captions,
		"-map", "0:v", "-map", "1:a", "-map", "2:s", "-map", "2:s",
		"-c:v", "libx264", "-g", "20", "-bf", "3", "-c:a", "ac3", "-c:s", "srt", path); err != nil {
		t.Fatal(err)
	}
	caps, err := capabilities.Detect(ctx, runner, capabilities.DetectOptions{SkipHWTests: true})
	if err != nil {
		t.Fatal(err)
	}
	kf, err := ProbeVideoKeyframeTimes(ctx, runner, path)
	if err != nil {
		t.Fatal(err)
	}
	list := BuildVODSegmentListKeyframe(16, 2, 0, kf)
	outDir := t.TempDir()
	vtt := filepath.Join(outDir, "captions.vtt")
	opts := HLSVODJobOptions{
		Input: InputSource{URL: path, StreamType: probe.StreamFile}, OutputDir: outDir,
		StartIndex: 2, StartSec: list.Starts[2], StopIndex: 5, SegmentSec: 2,
		VideoCopy: true, InputVideoCodec: "h264", KeyframeSeekTimes: kf, SegmentList: &list,
		SubtitleOutputs: []VODSubtitleOutput{{StreamIndex: 3, Path: vtt}},
	}
	job, err := StartHLSVODSegmentJob(ctx, runner, caps, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := job.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(HLSVODSegmentPath(outDir, 2)); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(vtt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "00:05.") || !strings.Contains(string(content), " --> 00:11.") ||
		!strings.Contains(string(content), "selected cue") || strings.Contains(string(content), "late cue") {
		t.Fatalf("unexpected combined subtitle output: %s", content)
	}
	window, err := probe.ExtractSubtitleWindow(ctx, runner, path, 3, 4, 6)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(window, "00:01.") || !strings.Contains(window, "selected cue") || strings.Contains(window, "late cue") {
		t.Fatalf("unexpected independent subtitle output: %s", window)
	}

	// A seek between video keyframes can read preroll. Its offset must
	// not move the cue on the subtitle clock.
	window, err = probe.ExtractSubtitleWindow(ctx, runner, path, 3, 4.25, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(window, "00:00.75") || !strings.Contains(window, "selected cue") {
		t.Fatalf("subtitle timestamp includes the video preroll: %s", window)
	}

	// Compare the AAC join to the same jobs without subtitles. Both jobs
	// can contain packets around the boundary because of AAC priming and B-frame
	// reordering. The subtitle output must not shift timestamps or create a gap.
	var baselineLast, baselineNext float64
	for _, mode := range []struct {
		before, after bool
	}{
		{false, false},
		{true, false},
		{false, true},
		{true, true},
	} {
		opts.OutputDir = t.TempDir()
		opts.StartIndex, opts.StartSec, opts.StopIndex = 2, list.Starts[2], 5
		opts.SubtitleOutputs = nil
		if mode.before {
			opts.SubtitleOutputs = []VODSubtitleOutput{{StreamIndex: 3, Path: filepath.Join(opts.OutputDir, "before.vtt")}}
		}
		job, err := StartHLSVODSegmentJob(ctx, runner, caps, opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := job.Wait(); err != nil {
			t.Fatal(err)
		}
		first := subtitleTestAACPackets(t, ctx, ffprobe, opts.OutputDir, 4)

		opts.StartIndex, opts.StartSec, opts.StopIndex = 5, list.Starts[5], 7
		opts.SubtitleOutputs = nil
		if mode.after {
			opts.SubtitleOutputs = []VODSubtitleOutput{{StreamIndex: 3, Path: filepath.Join(opts.OutputDir, "after.vtt")}}
		}
		job, err = StartHLSVODSegmentJob(ctx, runner, caps, opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := job.Wait(); err != nil {
			t.Fatal(err)
		}
		second := subtitleTestAACPackets(t, ctx, ffprobe, opts.OutputDir, 5)
		last, next := first[len(first)-1], second[0]
		t.Logf("subtitle outputs before=%t after=%t: AAC packet timestamps %.3f → %.3f", mode.before, mode.after, last, next)
		if !mode.before && !mode.after {
			baselineLast, baselineNext = last, next
			continue
		}
		const packet = 1024.0 / 48000
		if math.Abs(next-baselineNext) > packet+0.001 || next-last > 2*packet+0.001 {
			t.Fatalf("subtitle output changed the AAC join: %.3f → %.3f (baseline %.3f → %.3f)", last, next, baselineLast, baselineNext)
		}
	}

}

func subtitleTestAACPackets(t *testing.T, ctx context.Context, ffprobe, dir string, index int) []float64 {
	t.Helper()
	init, err := os.ReadFile(HLSVODInitPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	fragment, err := os.ReadFile(HLSVODSegmentPath(dir, index))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", "a:0", "-show_packets",
		"-show_entries", "packet=pts_time", "-of", "json", "-i", "pipe:0")
	cmd.Stdin = bytes.NewReader(append(init, fragment...))
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Packets []struct {
			PTS string `json:"pts_time"`
		} `json:"packets"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	var pts []float64
	for _, packet := range result.Packets {
		timestamp, err := strconv.ParseFloat(packet.PTS, 64)
		if err != nil {
			t.Fatal(err)
		}
		pts = append(pts, timestamp)
	}
	if len(pts) == 0 {
		t.Fatalf("no audio packets in segment %d", index)
	}
	return pts
}
