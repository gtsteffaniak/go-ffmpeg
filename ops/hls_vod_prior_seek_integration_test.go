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

func TestHLSVODCopyResumeDropsPriorGOP(t *testing.T) {
	ffmpegPath, ffprobePath := integrationFFmpegPaths(t)
	input := filepath.Join(t.TempDir(), "bframes-ac3.mkv")
	runFFmpegTB(t, ffmpegPath, "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=128x96:rate=24",
		"-f", "lavfi", "-i", "sine=sample_rate=48000",
		"-t", "18", "-c:v", "libx264", "-g", "72", "-keyint_min", "72",
		"-sc_threshold", "0", "-bf", "3", "-c:a", "ac3", input)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	runner := &ffexec.Runner{FFmpegPath: ffmpegPath, FFprobePath: ffprobePath}
	caps, err := capabilities.Detect(ctx, runner, capabilities.DetectOptions{SkipHWTests: true})
	if err != nil {
		t.Fatal(err)
	}
	kf, err := ProbeVideoKeyframeTimes(ctx, runner, input)
	if err != nil {
		t.Fatal(err)
	}
	list := BuildVODSegmentListKeyframe(18, 4, 0, kf)
	if list.Count() < 3 || math.Abs(list.Starts[1]-6) > 0.001 {
		t.Fatalf("unexpected keyframe grid: %v", list.Starts)
	}

	type packet struct {
		PTS      string `json:"pts_time"`
		Duration string `json:"duration_time"`
		Flags    string `json:"flags"`
		Hash     string `json:"data_hash"`
	}
	probePackets := func(stream, source string, data []byte) []packet {
		t.Helper()
		cmd := exec.CommandContext(ctx, ffprobePath, "-v", "error",
			"-select_streams", stream, "-show_packets", "-show_data_hash", "sha256",
			"-show_entries", "packet=pts_time,duration_time,flags,data_hash",
			"-of", "json", "-i", source)
		if data != nil {
			cmd.Stdin = bytes.NewReader(data)
		}
		raw, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var result struct {
			Packets []packet `json:"packets"`
		}
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result.Packets
	}
	var expectedHash string
	for _, p := range probePackets("v:0", input, nil) {
		pts, err := strconv.ParseFloat(p.PTS, 64)
		if err == nil && math.Abs(pts-list.Starts[1]) < 0.001 && strings.Contains(p.Flags, "K") {
			expectedHash = p.Hash
			break
		}
	}
	if expectedHash == "" {
		t.Fatal("missing source keyframe at resume boundary")
	}
	out := t.TempDir()
	job, err := StartHLSVODSegmentJob(ctx, runner, caps, HLSVODJobOptions{
		Input:             InputSource{URL: input, StreamType: probe.StreamFile},
		OutputDir:         out,
		StartIndex:        1,
		StartSec:          list.Starts[1],
		SegmentSec:        4,
		VideoCopy:         true,
		InputVideoCodec:   "h264",
		KeyframeSeekTimes: kf,
		SegmentList:       &list,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := job.Wait(); err != nil {
		t.Fatal(err)
	}
	init, err := os.ReadFile(HLSVODInitPath(out))
	if err != nil {
		t.Fatal(err)
	}
	media, err := os.ReadFile(HLSVODSegmentPath(out, 1))
	if err != nil {
		t.Fatal(err)
	}
	data := append(init, media...)
	video := probePackets("v:0", "pipe:0", data)
	if len(video) == 0 || video[0].Hash != expectedHash {
		t.Fatalf("first copied video packet is not the requested source keyframe")
	}
	audio := probePackets("a:0", "pipe:0", data)
	// The common-timeline mode must not rebase a resumed
	// job to zero. Allow the codec's small reorder/priming offset.
	if len(video) > 0 && len(audio) > 0 {
		for _, p := range []packet{video[0], audio[0]} {
			pts, err := strconv.ParseFloat(p.PTS, 64)
			if err != nil || math.Abs(pts-list.Starts[1]) > 0.15 {
				t.Fatalf("resume timestamp %s not anchored near %.3f", p.PTS, list.Starts[1])
			}
		}
	}
	if len(audio) < 130 {
		t.Fatalf("first resumed segment lacks continuous audio: %d packets", len(audio))
	}
	for i, p := range audio {
		duration, err := strconv.ParseFloat(p.Duration, 64)
		// AAC-LC at 48 kHz has 1024 samples per packet. A shortened
		// final packet is allowed, but a stretched packet is not.
		if err != nil || duration <= 0 || duration > 1024.0/48000.0+0.001 {
			t.Fatalf("unexpected AAC duration at packet %d: %s", i, p.Duration)
		}
	}
	for i := 1; i < len(audio); i++ {
		prev, err1 := strconv.ParseFloat(audio[i-1].PTS, 64)
		next, err2 := strconv.ParseFloat(audio[i].PTS, 64)
		if err1 != nil || err2 != nil || next <= prev || next-prev > 0.125 {
			t.Fatalf("unexpected AAC timestamp gap at packet %d: %s -> %s", i, audio[i-1].PTS, audio[i].PTS)
		}
	}
}
