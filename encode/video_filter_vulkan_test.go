package encode_test

import (
	"strings"
	"testing"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	"github.com/gtsteffaniak/go-ffmpeg/encode"
	"github.com/gtsteffaniak/go-ffmpeg/platform"
)

func TestVulkanVideoFiltersInitAndUpload(t *testing.T) {
	caps := capabilities.NewCapabilities()
	caps.Platform = platform.Info{OS: "linux", Details: map[string]string{"render_device": "/dev/dri/renderD128"}}
	caps.Filters["scale_vulkan"] = true
	caps.Encoders["h264_vulkan"] = capabilities.EncoderCapability{Name: "h264_vulkan", Kind: "vulkan", Compiled: true, Available: true}
	caps.CodecMatrix[capabilities.CodecH264] = capabilities.CodecSupport{
		Hardware: map[capabilities.AccelType]string{capabilities.AccelVulkan: "h264_vulkan"},
		Preferred: capabilities.EncoderSelection{
			Encoder: "h264_vulkan",
			Accel:   capabilities.AccelVulkan,
			Kind:    "vulkan",
		},
	}
	r := encode.NewResolver(caps)
	args, err := r.VideoFilterArgs(encode.VideoProfile{Codec: encode.CodecH264}, encode.VideoDecodeProfile{}, 720)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "vulkan=vk") || !strings.Contains(joined, "hwupload") {
		t.Fatalf("args=%v", args)
	}
	if strings.Count(joined, "-filter_hw_device") != 1 {
		t.Fatalf("want exactly one -filter_hw_device, args=%v", args)
	}
}

func vulkanEncoderCaps() *capabilities.Capabilities {
	caps := capabilities.NewCapabilities()
	caps.Platform = platform.Info{OS: "linux", Details: map[string]string{"render_device": "/dev/dri/renderD128"}}
	caps.Filters["scale_vulkan"] = true
	caps.Encoders["h264_vulkan"] = capabilities.EncoderCapability{Name: "h264_vulkan", Kind: "vulkan", Compiled: true, Available: true}
	caps.Decoders["hwaccel:vulkan:h264"] = capabilities.DecoderCapability{Name: "hwaccel:vulkan:h264", Compiled: true, Available: true, Kind: "vulkan"}
	vkDec := capabilities.DecoderSelection{
		Decoder: "hwaccel:vulkan:h264",
		Accel:   capabilities.AccelVulkan,
		Kind:    "vulkan",
		SWCodec: "h264",
	}
	caps.CodecMatrix[capabilities.CodecH264] = capabilities.CodecSupport{
		Hardware:        map[capabilities.AccelType]string{capabilities.AccelVulkan: "h264_vulkan"},
		Preferred:       capabilities.EncoderSelection{Encoder: "h264_vulkan", Accel: capabilities.AccelVulkan, Kind: "vulkan"},
		DecodePreferred: vkDec,
	}
	return caps
}

// Vulkan encode with Vulkan decode must not pass -filter_hw_device twice (decode inits
// the device before -i; filters set it once after -i).
func TestVulkanVideoFiltersHwDecodeSingleFilterDevice(t *testing.T) {
	r := encode.NewResolver(vulkanEncoderCaps())
	args, err := r.VideoFilterArgs(encode.VideoProfile{Codec: encode.CodecH264}, encode.VideoDecodeProfile{Codec: capabilities.CodecH264}, 720)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Count(joined, "-filter_hw_device") != 1 {
		t.Fatalf("want exactly one -filter_hw_device, args=%v", args)
	}
	if strings.Contains(joined, "-init_hw_device") {
		t.Fatalf("hw decode must not re-init device in filter args: %v", args)
	}
}
