package ops

import (
	"strings"
	"testing"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
)

func TestExplicitVODCopyDropsPriorSeekPackets(t *testing.T) {
	kf := []float64{0, 3, 6, 9, 12}
	list := BuildVODSegmentListKeyframe(15, 4, 0, kf)
	for _, tc := range []struct {
		name  string
		start int
		remux bool
		grid  bool
		want  bool
	}{
		{"resume", 1, false, true, true},
		{"from zero", 0, false, true, false},
		{"remux", 1, true, true, false},
		{"legacy", 1, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := HLSVODJobOptions{
				Input:             InputSource{URL: "/media/clip.mkv"},
				OutputDir:         "/cache/vod",
				StartIndex:        tc.start,
				StartSec:          list.Starts[tc.start],
				SegmentSec:        4,
				VideoCopy:         !tc.remux,
				Remux:             tc.remux,
				InputVideoCodec:   "h264",
				KeyframeSeekTimes: kf,
			}
			if tc.grid {
				opts.SegmentList = &list
			}
			args, err := BuildHLSVODFFmpegArgs(&ffexec.Runner{FFmpegPath: "/usr/bin/ffmpeg"}, &capabilities.Capabilities{}, opts)
			if err != nil {
				t.Fatal(err)
			}
			joined := strings.Join(args, " ")
			if got := strings.Contains(joined, "-copypriorss 0"); got != tc.want {
				t.Fatalf("copypriorss present=%v want=%v: %s", got, tc.want, joined)
			}
			wantCommonTimeline := tc.grid && !tc.remux
			if got := strings.Contains(joined, "frag_discont:avoid_negative_ts=disabled"); got != wantCommonTimeline {
				t.Fatalf("inner timestamp preservation=%v want=%v: %s", got, wantCommonTimeline, joined)
			}
			if tc.want && strings.Index(joined, "-copypriorss 0") < strings.Index(joined, "-i ") {
				t.Fatal("copypriorss must be an output option")
			}
		})
	}
}
