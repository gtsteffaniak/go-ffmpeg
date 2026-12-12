package capabilities

import (
	"strings"
	"testing"

	"github.com/gtsteffaniak/go-ffmpeg/platform"
)

func TestParseHWAccelKey(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		hwAccel string
		swCodec string
		ok      bool
	}{
		{"videotoolbox h264", "hwaccel:videotoolbox:h264", "videotoolbox", "h264", true},
		{"vaapi hevc", "hwaccel:vaapi:hevc", "vaapi", "hevc", true},
		{"not hwaccel", "h264", "", "", false},
		{"malformed", "hwaccel:videotoolbox", "", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hw, sw, ok := ParseHWAccelKey(tc.in)
			if ok != tc.ok || hw != tc.hwAccel || sw != tc.swCodec {
				t.Fatalf("ParseHWAccelKey(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.in, hw, sw, ok, tc.hwAccel, tc.swCodec, tc.ok)
			}
		})
	}
}

func TestHWDecodeSmokeArgsVideoToolbox(t *testing.T) {
	cases := []struct {
		name      string
		decoder   string
		bitstream string
		swCodec   string
	}{
		{"h264", "hwaccel:videotoolbox:h264", "/tmp/test.h264", "h264"},
		{"vp9", "hwaccel:videotoolbox:vp9", "/tmp/test.ivf", "vp9"},
		{"av1", "hwaccel:videotoolbox:av1", "/tmp/test.mp4", "av1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args := hwDecodeSmokeArgs(tc.decoder, tc.bitstream, "videotoolbox", tc.swCodec, platform.Info{})
			if args == nil {
				t.Fatal("expected videotoolbox decode smoke args")
			}
			joined := strings.Join(args, " ")
			for _, want := range []string{"-hwaccel", "videotoolbox", "-c:v", tc.swCodec, "-i", tc.bitstream} {
				if !strings.Contains(joined, want) {
					t.Fatalf("args %v missing %q", args, want)
				}
			}
		})
	}
}

func TestHWDecodeSmokeRejectsSoftwareFallback(t *testing.T) {
	output := "[hevc] No support for codec hevc profile 1.\n[hevc] Failed setup for format vaapi: hwaccel initialisation returned error."
	if hardwareDecodeFailure(output) == "" {
		t.Fatal("software fallback must not be reported as hardware decode")
	}
	if hardwareDecodeFailure("frame=3") != "" {
		t.Fatal("successful decode incorrectly rejected")
	}
}

func TestHWDecodeSmokeRequiresFrames(t *testing.T) {
	if hardwareDecodeProducedFrames("frame=0\nprogress=end\n") {
		t.Fatal("empty output is not successful decode")
	}
	if !hardwareDecodeProducedFrames("frame=3\nprogress=end\n") {
		t.Fatal("decoded frames not recognized")
	}
}

func TestHWDecodeSmokeArgsVAAPIRequireHardwareFrames(t *testing.T) {
	args := strings.Join(hwDecodeSmokeArgs("hwaccel:vaapi:hevc", "/tmp/test.hevc", "vaapi", "hevc", platform.Info{}), " ")
	for _, want := range []string{"-xerror", "-progress pipe:1", "-hwaccel_output_format vaapi", "-vf hwdownload,format=nv12"} {
		if !strings.Contains(args, want) {
			t.Fatalf("args %q missing %q", args, want)
		}
	}
}
