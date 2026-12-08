//go:build integration

package ops

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/mp4"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

func TestHLSVODExclusiveCopyStop(t *testing.T) {
	ffmpegPath, ffprobePath := integrationFFmpegPaths(t)
	input := filepath.Join(t.TempDir(), "bounded-copy.mp4")
	generateIntegrationH264MP4GOP(t, ffmpegPath, input, 36, 72)
	runner := &ffexec.Runner{FFmpegPath: ffmpegPath, FFprobePath: ffprobePath}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	caps, err := capabilities.Detect(ctx, runner, capabilities.DetectOptions{SkipHWTests: true})
	if err != nil {
		t.Fatal(err)
	}
	kf, err := ProbeVideoKeyframeTimes(ctx, runner, input)
	if err != nil {
		t.Fatal(err)
	}
	list := BuildVODSegmentListKeyframe(36, 4, 0, kf)
	// From-zero cases do not depend on the separate mid-file input -t fix.
	for _, stop := range []int{1, 3} {
		outDir := t.TempDir()
		job, err := StartHLSVODSegmentJob(ctx, runner, caps, HLSVODJobOptions{
			Input:             InputSource{URL: input, StreamType: probe.StreamFile},
			OutputDir:         outDir,
			StopIndex:         stop,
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
		files, err := filepath.Glob(filepath.Join(outDir, HLSVODSegmentSubdir, "*.m4s"))
		if err != nil || len(files) != stop {
			t.Fatalf("exclusive stop %d: files=%v err=%v", stop, files, err)
		}
		init, err := os.ReadFile(HLSVODInitPath(outDir))
		if err != nil {
			t.Fatal(err)
		}
		ts := mp4.TrackTimescalesFromInit(init)
		for i := 0; i < stop; i++ {
			media, err := os.ReadFile(HLSVODSegmentPath(outDir, i))
			if err != nil {
				t.Fatal(err)
			}
			dur := mp4.FragmentDurationSecWithTimescales(media, ts)
			// Input -t can retain reordered packets at the exclusive bound.
			// This 24 fps H.264 fixture may include two extra decoded frames
			// in the final segment. Allow that spill only at the job boundary;
			// interior segments and the lower duration bound remain strict.
			upperTol := mp4.DefaultHLSTimeToleranceSec
			if i == stop-1 {
				upperTol = 2.0/24.0 + 0.001
			}
			if dur < list.Durations[i]-mp4.DefaultHLSTimeToleranceSec || dur > list.Durations[i]+upperTol {
				t.Fatalf("segment %d: duration %.3f, planned %.3f", i, dur, list.Durations[i])
			}
		}
	}
}
