package capabilities

// KnownEncoders lists encoders the library probes during detection.
var KnownEncoders = []struct {
	Name string
	Kind string
	HW   bool
}{
	// Software H.264/HEVC/AV1/VP9
	{"libx264", "software", false},
	{"libx265", "software", false},
	{"libsvtav1", "software", false},
	{"librav1e", "software", false},
	{"libaom-av1", "software", false},
	{"libvpx-vp9", "software", false},
	{"libvvenc", "software", false},
	// Native
	{"mjpeg", "native", false},
	{"png", "native", false},
	{"libwebp", "software", false},
	{"webp", "native", false},
	{"aac", "native", false},
	{"libmp3lame", "software", false},
	{"libopus", "software", false},
	{"flac", "native", false},
	// NVENC
	{"h264_nvenc", "nvenc", true},
	{"hevc_nvenc", "nvenc", true},
	{"av1_nvenc", "nvenc", true},
	{"vp9_nvenc", "nvenc", true},
	// AMF
	{"h264_amf", "amf", true},
	{"hevc_amf", "amf", true},
	{"av1_amf", "amf", true},
	{"vp9_amf", "amf", true},
	// QSV
	{"h264_qsv", "qsv", true},
	{"hevc_qsv", "qsv", true},
	{"av1_qsv", "qsv", true},
	{"vp9_qsv", "qsv", true},
	// VAAPI (d3d12 path in WSL)
	{"h264_vaapi", "vaapi", true},
	{"av1_vaapi", "vaapi", true},
	{"vp9_vaapi", "vaapi", true},
	{"hevc_vaapi", "vaapi", true},
	// Vulkan (cross-vendor when driver supports VK video encode)
	{"h264_vulkan", "vulkan", true},
	{"hevc_vulkan", "vulkan", true},
	{"av1_vulkan", "vulkan", true},
	// VideoToolbox (macOS)
	{"h264_videotoolbox", "videotoolbox", true},
	{"hevc_videotoolbox", "videotoolbox", true},
	// Raspberry Pi V4L2 M2M (Pi 4 H.264; Pi 5 HEVC decode paths when compiled)
	{"h264_v4l2m2m", "v4l2m2m", true},
	{"hevc_v4l2m2m", "v4l2m2m", true},
}

// KnownFilters lists filters required by library operations.
var KnownFilters = []string{
	"scale", "scale_vt", "scale_vulkan", "scale_vaapi", "scale_cuda", "scale_qsv", "format", "hwupload", "hwdownload", "segment", "concat", "tile", "select",
	"transpose", "hflip", "vflip", "fps", "setpts", "crop", "tblend", "signalstats", "metadata",
}

// KnownProtocols lists protocols required by library operations.
var KnownProtocols = []string{
	"file", "http", "https", "rtsp", "hls", "tcp", "pipe",
}

// CodecEncoderMap maps logical codec + accel to ffmpeg encoder name.
func CodecEncoderMap(codec VideoCodec, accel AccelType) string {
	switch codec {
	case CodecH264:
		switch accel {
		case AccelNVENC:
			return "h264_nvenc"
		case AccelAMF:
			return "h264_amf"
		case AccelQSV:
			return "h264_qsv"
		case AccelVAAPI, AccelD3D12:
			return "h264_vaapi"
		case AccelVideoToolbox:
			return "h264_videotoolbox"
		case AccelV4L2M2M:
			return "h264_v4l2m2m"
		case AccelVulkan:
			return "h264_vulkan"
		}
	case CodecAV1:
		switch accel {
		case AccelNVENC:
			return "av1_nvenc"
		case AccelAMF:
			return "av1_amf"
		case AccelQSV:
			return "av1_qsv"
		case AccelVAAPI, AccelD3D12:
			return "av1_vaapi"
		case AccelVulkan:
			return "av1_vulkan"
		}
	case CodecVP9:
		switch accel {
		case AccelNVENC:
			return "vp9_nvenc"
		case AccelAMF:
			return "vp9_amf"
		case AccelQSV:
			return "vp9_qsv"
		case AccelVAAPI, AccelD3D12:
			return "vp9_vaapi"
		}
	case CodecHEVC:
		switch accel {
		case AccelNVENC:
			return "hevc_nvenc"
		case AccelAMF:
			return "hevc_amf"
		case AccelQSV:
			return "hevc_qsv"
		case AccelVAAPI, AccelD3D12:
			return "hevc_vaapi"
		case AccelVideoToolbox:
			return "hevc_videotoolbox"
		case AccelV4L2M2M:
			return "hevc_v4l2m2m"
		case AccelVulkan:
			return "hevc_vulkan"
		}
	}
	return ""
}

// SoftwareFallback returns software encoder names for a codec, in preference order.
func SoftwareFallback(codec VideoCodec) []string {
	switch codec {
	case CodecH264:
		return []string{"libx264"}
	case CodecAV1:
		return []string{"libsvtav1", "librav1e", "libaom-av1"}
	case CodecVP9:
		return []string{"libvpx-vp9"}
	case CodecHEVC:
		return []string{"libx265", "libvvenc"}
	default:
		return nil
	}
}

// IsHardwareEncoder reports whether an encoder requires smoke testing.
func IsHardwareEncoder(name string) bool {
	for _, e := range KnownEncoders {
		if e.Name == name {
			return e.HW
		}
	}
	return false
}
