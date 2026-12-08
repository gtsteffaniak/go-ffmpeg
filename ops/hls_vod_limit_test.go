package ops

import (
	"math"
	"reflect"
	"testing"
)

func TestSplitOversizedVODCopySegments(t *testing.T) {
	t.Parallel()
	// Real-world problematic interval, on a normalized timeline.
	list := VODSegmentList{Starts: []float64{4256.214, 4260.214, 4272.977}, Durations: []float64{4, 12.763, 4}, SegmentSec: 4}
	kf := []float64{4256.214, 4260.214, 4262.550, 4272.977, 4276.977}
	got, changed := SplitOversizedVODCopySegments(list, kf, 12)
	if !changed || got.Count() != 4 || got.SegmentSec != 4 {
		t.Fatalf("unexpected result: changed=%v list=%+v", changed, got)
	}
	wantStarts := []float64{4256.214, 4260.214, 4262.550, 4272.977}
	wantDurs := []float64{4, 2.336, 10.427, 4}
	for i := range wantStarts {
		if math.Abs(got.Starts[i]-wantStarts[i]) > 1e-8 || math.Abs(got.Durations[i]-wantDurs[i]) > 1e-8 {
			t.Fatalf("segment %d: %+v", i, got)
		}
	}
	if list.Count() != 3 || list.Durations[1] != 12.763 {
		t.Fatalf("input list mutated: %+v", list)
	}
}

func TestSplitOversizedVODCopySegmentsNoChange(t *testing.T) {
	t.Parallel()
	list := BuildVODSegmentListKeyframe(30, 4, 0, []float64{0, 3, 6, 9, 12, 15, 18, 21, 24, 27})
	got, changed := SplitOversizedVODCopySegments(list, []float64{0, 3, 6, 9, 12, 15, 18, 21, 24, 27}, 12)
	if changed || !reflect.DeepEqual(got, list) {
		t.Fatalf("valid list changed: %+v", got)
	}
}

func TestSplitOversizedVODCopySegmentsCannotSplit(t *testing.T) {
	t.Parallel()
	// The first segment is fixable, but the second has a genuinely long GOP.
	// Return the original list atomically so the host can choose transcode.
	list := VODSegmentList{Starts: []float64{0, 14}, Durations: []float64{14, 14}, SegmentSec: 4}
	got, changed := SplitOversizedVODCopySegments(list, []float64{0, 3, 14, 28}, 12)
	if changed || !reflect.DeepEqual(got, list) {
		t.Fatalf("unsplittable list changed: %+v", got)
	}
}

func TestSplitOversizedVODCopySegmentsTinyTail(t *testing.T) {
	t.Parallel()
	list := VODSegmentList{Starts: []float64{0}, Durations: []float64{12.2}, SegmentSec: 4}
	got, changed := SplitOversizedVODCopySegments(list, []float64{0, 4, 12}, 12)
	if !changed || !reflect.DeepEqual(got.Starts, []float64{0, 4}) || math.Abs(got.Durations[1]-8.2) > 1e-8 {
		t.Fatalf("tiny tail not avoided: %+v", got)
	}
}

func TestSplitOversizedVODCopySegmentsMultipleCuts(t *testing.T) {
	t.Parallel()
	list := VODSegmentList{Starts: []float64{0}, Durations: []float64{30}, SegmentSec: 4}
	got, changed := SplitOversizedVODCopySegments(list, []float64{0, 9, 18, 27}, 12)
	if !changed || !reflect.DeepEqual(got.Starts, []float64{0, 9, 18}) || !reflect.DeepEqual(got.Durations, []float64{9, 9, 12}) {
		t.Fatalf("multiple cuts not applied: %+v", got)
	}
}
