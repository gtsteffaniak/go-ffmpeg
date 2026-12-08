package ops

import (
	"strings"
	"testing"
)

func TestExplicitVODCopyCutsExcludeStopIndex(t *testing.T) {
	t.Parallel()
	list := VODSegmentList{Starts: []float64{0, 4, 8, 12, 16}, Durations: []float64{4, 4, 4, 4, 4}, SegmentSec: 4}
	for _, tc := range []struct {
		name      string
		start     int
		stop      int
		wantTimes string
	}{
		{"bounded", 1, 4, "3.999,7.999"},
		{"single", 1, 2, "15.999"},
		{"unbounded", 1, 0, "3.999,7.999,11.999"},
		{"last", 4, 0, "39.999"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := appendVODCopyExplicitSegmentMuxerArgs(nil, HLSVODJobOptions{
				StartIndex:  tc.start,
				StartSec:    list.Starts[tc.start],
				StopIndex:   tc.stop,
				SegmentList: &list,
			})
			for i, arg := range args {
				if arg == "-segment_times" && i+1 < len(args) {
					if args[i+1] != tc.wantTimes {
						t.Fatalf("cut times=%q want %q", args[i+1], tc.wantTimes)
					}
					return
				}
			}
			t.Fatalf("missing explicit segment times: %s", strings.Join(args, " "))
		})
	}
	if list.Count() != 5 || len(list.Durations) != 5 {
		t.Fatal("input list was changed")
	}
}
