package exec

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// WriteConcatWindow makes a single-file concat input with a demuxer-wide
// outpoint. An input -t alone is per stream: a sparse subtitle track can
// otherwise make FFmpeg read to its next packet even after audio and video stop.
func WriteConcatWindow(path string, start, duration float64) (string, error) {
	if math.IsNaN(start) || math.IsInf(start, 0) || math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 || math.IsInf(start+duration, 0) {
		return "", fmt.Errorf("invalid concat window")
	}
	return writeConcatInput(path, start, duration, true)
}

// WriteConcatStart makes a single-file concat input with an absolute inpoint
// but no demuxer-wide outpoint. The caller must bound the selected output.
func WriteConcatStart(path string, start float64) (string, error) {
	if math.IsNaN(start) || math.IsInf(start, 0) {
		return "", fmt.Errorf("invalid concat start")
	}
	return writeConcatInput(path, start, 0, false)
}

func writeConcatInput(path string, start, duration float64, bounded bool) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(absolute, "\x00\r\n") {
		return "", fmt.Errorf("concat input path contains a NUL or line break")
	}
	f, err := os.CreateTemp("", "go-ffmpeg-window-*.ffconcat")
	if err != nil {
		return "", err
	}
	quoted := strings.ReplaceAll(filepath.ToSlash(absolute), "'", "'\\''")
	_, writeErr := fmt.Fprintf(f, "ffconcat version 1.0\nfile 'file:%s'\ninpoint %.6f\n", quoted, start)
	if writeErr == nil && bounded {
		_, writeErr = fmt.Fprintf(f, "outpoint %.6f\n", start+duration)
	}
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(f.Name())
		if writeErr != nil {
			return "", writeErr
		}
		return "", closeErr
	}
	return f.Name(), nil
}
