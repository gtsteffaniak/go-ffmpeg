package encode_test

import (
	"strings"
	"testing"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	"github.com/gtsteffaniak/go-ffmpeg/encode"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

func TestVAAPIEncoderConsumesHardwareSurfaces(t *testing.T) {
	caps := hwFilterCaps("h264_vaapi", capabilities.AccelVAAPI, "vaapi", capabilities.DecoderSelection{Decoder: "hevc", Accel: capabilities.AccelNone})
	args, err := encode.NewResolver(caps).VideoEncoderArgs(encode.VideoProfile{Codec: encode.CodecH264})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(args, " "), "-pix_fmt vaapi") {
		t.Fatalf("VAAPI encoder requires hardware frames: %v", args)
	}
}

func TestHLSDecodeProfilePreservesBitDepth(t *testing.T) {
	for _, pixel := range []string{"yuv420p10le", "p010le"} {
		p := encode.HLSDecodeProfileForOnDemand(probe.StreamInfo{VideoCodec: "hevc", PixelFormat: pixel})
		if p.BitDepth != 10 {
			t.Fatalf("%s: bit depth = %d, want 10", pixel, p.BitDepth)
		}
	}
}
