package ops

import "sort"

// SplitOversizedVODCopySegments splits only segments exceeding maxSec at
// existing video keyframes. Keyframes must be sorted, sanitized and on the
// same media timeline as list. Use only with explicit-cut copy/remux jobs,
// not with the automatic HLS muxer. The original list is returned unchanged
// if no split is needed or any oversized segment cannot be split safely.
// In particular, this does not turn a genuinely long GOP into a copy plan.
func SplitOversizedVODCopySegments(list VODSegmentList, keyframes []float64, maxSec float64) (VODSegmentList, bool) {
	if len(keyframes) == 0 || !(maxSec >= hlsMinSegmentDurationSec) || len(list.Starts) != len(list.Durations) {
		return list, false
	}
	needed := false
	for _, dur := range list.Durations {
		if dur > maxSec {
			needed = true
			break
		}
	}
	if !needed {
		return list, false
	}

	out := VODSegmentList{SegmentSec: list.SegmentSec}
	for i, start := range list.Starts {
		dur := list.Durations[i]
		if dur <= maxSec {
			out.Starts = append(out.Starts, start)
			out.Durations = append(out.Durations, dur)
			continue
		}
		end := start + dur
		for end-start > maxSec {
			// Prefer the latest cut within the cap that leaves a playable
			// tail. A very short GOP or tail must not create tiny segments.
			j := sort.Search(len(keyframes), func(j int) bool {
				return keyframes[j] > start+maxSec
			}) - 1
			for j >= 0 && (keyframes[j]-start > maxSec || end-keyframes[j] < hlsMinSegmentDurationSec) {
				j--
			}
			if j < 0 || keyframes[j]-start < hlsMinSegmentDurationSec {
				return list, false
			}
			cut := keyframes[j]
			out.Starts = append(out.Starts, start)
			out.Durations = append(out.Durations, cut-start)
			start = cut
		}
		out.Starts = append(out.Starts, start)
		out.Durations = append(out.Durations, end-start)
	}
	return out, true
}
