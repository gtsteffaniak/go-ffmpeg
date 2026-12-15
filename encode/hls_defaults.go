package encode

import (
	"fmt"
	"strings"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// IsKnownHLSInputVideoCodec reports whether the source codec has a first-class HLS
// hardware decode path (H.264, HEVC, VP9, AV1).
func IsKnownHLSInputVideoCodec(name string) bool {
	return isKnownHLSInputVideoCodec(name)
}

// HLSDecodeProfileForOnDemand selects input decode for HLS transcode (continuous or segment).
func HLSDecodeProfileForOnDemand(info probe.StreamInfo) VideoDecodeProfile {
	if !isKnownHLSInputVideoCodec(info.VideoCodec) {
		return VideoDecodeProfile{ForceSoftware: true}
	}
	return VideoDecodeProfile{
		Codec:    probeVideoCodec(info.VideoCodec),
		BitDepth: hlsInputBitDepth(info.PixelFormat),
	}
}

// DefaultHLSVideoProfile returns safe H.264 transcode defaults when the caller
// does not supply encode settings (medium preset, resolution-aware bitrate).
func DefaultHLSVideoProfile(maxHeight int) VideoProfile {
	targetKbps := defaultHLSBitrateKbps(maxHeight)
	return VideoProfile{
		Codec:        CodecH264,
		OutputHeight: maxHeight,
		Quality:      PresetMedium,
		Bitrate: BitrateConfig{
			Target:  fmt.Sprintf("%dk", targetKbps),
			Min:     fmt.Sprintf("%dk", targetKbps/2),
			Max:     fmt.Sprintf("%dk", targetKbps*3/2),
			BufSize: fmt.Sprintf("%dk", targetKbps*2),
		},
	}
}

func defaultHLSBitrateKbps(maxHeight int) int {
	switch {
	case maxHeight >= 1080:
		return 5000
	case maxHeight >= 720:
		return 3500
	case maxHeight >= 480:
		return 2000
	default:
		return 1500
	}
}

func isKnownHLSInputVideoCodec(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "h264", "avc", "avc1", "hevc", "h265", "vp9", "av1":
		return true
	default:
		return false
	}
}

func probeVideoCodec(name string) capabilities.VideoCodec {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "h264", "avc", "avc1":
		return capabilities.CodecH264
	case "hevc", "h265":
		return capabilities.CodecHEVC
	case "vp9":
		return capabilities.CodecVP9
	case "av1":
		return capabilities.CodecAV1
	default:
		return capabilities.CodecH264
	}
}

func hlsInputBitDepth(pixelFormat string) int {
	for _, depth := range []int{16, 14, 12, 10, 9} {
		suffix := fmt.Sprint(depth)
		if strings.HasSuffix(pixelFormat, suffix+"le") || strings.HasSuffix(pixelFormat, suffix+"be") {
			return depth
		}
	}
	switch pixelFormat {
	case "p010le", "p010be":
		return 10
	case "p012le", "p012be":
		return 12
	case "p016le", "p016be":
		return 16
	}
	return 8
}

func VideoProfileIsEmpty(p VideoProfile) bool {
	return p.Codec == ""
}

func VideoDecodeProfileIsEmpty(p VideoDecodeProfile) bool {
	return p.Codec == "" && !p.ForceSoftware && p.Accel == "" && p.Decoder == ""
}
