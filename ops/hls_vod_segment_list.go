package ops

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// HLSVODInternalSegmentListName is ffmpeg's live CSV segment list for explicit-cut copy jobs.
const HLSVODInternalSegmentListName = ".ffmpeg-vod-segments.csv"

func hlsVODSegmentListPath(outDir string) string {
	return filepath.Join(outDir, HLSVODInternalSegmentListName)
}

// hlsVODSegmentListIndices returns segment indices ffmpeg has finished (closed) in the live CSV list.
func hlsVODSegmentListIndices(outDir string) (map[int]bool, error) {
	path := hlsVODSegmentListPath(outDir)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make(map[int]bool)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// FFmpeg's CSV layout is filename,start_time,end_time.
		// Parse individual records so a partially written final row is ignored.
		reader := csv.NewReader(strings.NewReader(line))
		reader.FieldsPerRecord = 3
		parts, err := reader.Read()
		if err != nil {
			continue
		}
		if _, err := strconv.ParseFloat(parts[1], 64); err != nil {
			continue
		}
		if _, err := strconv.ParseFloat(parts[2], 64); err != nil {
			continue
		}
		name := filepath.Base(parts[0])
		if !strings.HasSuffix(name, ".m4s") {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimSuffix(name, ".m4s"))
		if err != nil || idx < 0 {
			continue
		}
		out[idx] = true
	}
	return out, nil
}

func hlsVODSegmentListHas(outDir string, index int) (bool, error) {
	indices, err := hlsVODSegmentListIndices(outDir)
	if err != nil {
		return false, err
	}
	return indices[index], nil
}

// hlsVODSegmentListHead returns the smallest segment index not yet listed as complete.
func hlsVODSegmentListHead(outDir string, jobStart int) (int, error) {
	indices, err := hlsVODSegmentListIndices(outDir)
	if err != nil {
		return jobStart, err
	}
	head := jobStart
	for indices[head] {
		head++
	}
	return head, nil
}
