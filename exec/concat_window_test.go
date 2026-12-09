package exec

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteConcatWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "it's a video.mkv")
	name, err := WriteConcatWindow(path, 4.25, 5)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(name)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "it'\\''s a video.mkv") ||
		!strings.Contains(string(data), "inpoint 4.250000\noutpoint 9.250000\n") {
		t.Fatalf("unexpected concat manifest: %q", data)
	}
}

func TestWriteConcatWindowRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		path            string
		start, duration float64
	}{
		{"video.mkv", math.NaN(), 1},
		{"video.mkv", 1, math.Inf(1)},
		{"video.mkv", 1, 0},
		{"video.mkv", math.MaxFloat64, math.MaxFloat64},
		{"video\nfile.mkv", 0, 1},
		{"video\x00file.mkv", 0, 1},
	} {
		name, err := WriteConcatWindow(tc.path, tc.start, tc.duration)
		if err == nil {
			os.Remove(name)
			t.Fatalf("accepted invalid input: %+v", tc)
		}
	}
}

func TestWriteConcatStart(t *testing.T) {
	name, err := WriteConcatStart(filepath.Join(t.TempDir(), "it's a video.mkv"), 14.25)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(name)
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "inpoint 14.250000\n") || strings.Contains(string(data), "outpoint") {
		t.Fatalf("unexpected concat manifest: %q", data)
	}
	if name, err := WriteConcatStart("video.mkv", math.Inf(1)); err == nil {
		os.Remove(name)
		t.Fatal("accepted infinite start")
	}
}
