//go:build integration

package ops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

func TestVODDolbyAudioConvertedToAAC(t *testing.T) {
	for _, audio := range []string{"ac3", "eac3"} {
		t.Run(audio, func(t *testing.T) {
			checkVODTracks(t, "h264", []string{"-c:v", "libx264", "-preset", "ultrafast"}, audio, HLSPipelineOptions{})
		})
	}
}

// Check the explicit segment muxer used for on-demand copy jobs. A codec
// accepted by a browser can still fail while writing the separate MP4 init.
func checkVODTracks(t *testing.T, video string, encoder []string, audio string, opts HLSPipelineOptions) {
	t.Helper()
	ff, fp := integrationFFmpegPaths(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	runner := &ffexec.Runner{FFmpegPath: ff, FFprobePath: fp}
	input := filepath.Join(t.TempDir(), "input.mkv")
	args := []string{"-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x96:rate=12", "-f", "lavfi", "-i", "sine=sample_rate=48000", "-t", "6"}
	args = append(args, encoder...)
	args = append(args, "-g", "24", "-c:a", audio, input)
	if out, err := exec.CommandContext(ctx, ff, args...).CombinedOutput(); err != nil {
		if strings.Contains(string(out), "Unknown encoder") {
			t.Skipf("missing fixture encoder: %s", out)
		}
		t.Fatalf("fixture: %v: %s", err, out)
	}
	info, err := probe.ProbeStream(ctx, runner, probe.ProbeStreamOptions{URL: input, StreamType: probe.StreamFile})
	if err != nil || info.VideoCodec != video || info.AudioCodec != audio {
		t.Fatalf("input: %+v, %v", info, err)
	}
	if opts.VideoSupported != nil {
		config, err := probe.ProbeStream(ctx, runner, probe.ProbeStreamOptions{URL: input, StreamType: probe.StreamFile, VideoConfigurationOnly: true})
		if err != nil || config.HasAudio || config.VideoCodecString == "" {
			t.Fatalf("video-only configuration: %+v, %v", config, err)
		}
	}
	plan := BuildHLSSegmentBuildInput(info, opts)
	if plan.Remux != (audio == "aac") || plan.VideoCopy != (audio != "aac") {
		t.Fatalf("unexpected pipeline: %+v", plan)
	}
	kf, err := ProbeVideoKeyframeTimes(ctx, runner, input)
	if err != nil {
		t.Fatal(err)
	}
	list := BuildVODSegmentListKeyframe(info.Duration, 2, info.StartTime, kf)
	if list.Count() < 2 {
		t.Fatalf("expected multiple segments, got %+v", list)
	}
	for _, i := range []int{0, 1} {
		dir := t.TempDir()
		job, err := StartHLSVODSegmentJob(ctx, runner, swH264Caps(), HLSVODJobOptions{
			Input: InputSource{URL: input, StreamType: probe.StreamFile}, OutputDir: dir,
			SegmentSec: 2, StartIndex: i, StartSec: list.Starts[i], KeyframeSeekTimes: kf, SegmentList: &list,
			InputVideoCodec: video, Remux: plan.Remux, VideoCopy: plan.VideoCopy,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := job.Wait(); err != nil {
			t.Fatal(err)
		}
		init, err := os.ReadFile(HLSVODInitPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		media, err := os.ReadFile(HLSVODSegmentPath(dir, i))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "fragment.mp4")
		if err := os.WriteFile(path, append(init, media...), 0600); err != nil {
			t.Fatal(err)
		}
		out, err := exec.CommandContext(ctx, fp, "-v", "error", "-show_entries", "stream=codec_name", "-of", "csv=p=0", path).CombinedOutput()
		if err != nil || strings.Join(strings.Fields(string(out)), ",") != video+",aac" {
			t.Fatalf("segment %d: %v, %s", i, err, out)
		}
		if out, err := exec.CommandContext(ctx, ff, "-v", "error", "-xerror", "-i", path, "-map", "0:v:0", "-map", "0:a:0", "-f", "null", "-").CombinedOutput(); err != nil {
			t.Fatalf("decode segment %d: %v: %s", i, err, out)
		}
	}
}

func TestVODNegotiatedVideoSeek(t *testing.T) {
	yes := true
	for _, tc := range []struct {
		codec   string
		encoder []string
	}{
		{"hevc", []string{"-c:v", "libx265", "-preset", "ultrafast", "-x265-params", "pools=2:log-level=error"}},
		{"av1", []string{"-c:v", "libaom-av1", "-cpu-used", "8", "-threads", "2"}},
		{"vp9", []string{"-c:v", "libvpx-vp9", "-deadline", "realtime", "-cpu-used", "8"}},
	} {
		for _, audio := range []string{"aac", "eac3"} {
			t.Run(tc.codec+"/"+audio, func(t *testing.T) {
				checkVODTracks(t, tc.codec, tc.encoder, audio, HLSPipelineOptions{VideoSupported: &yes})
			})
		}
	}
}
