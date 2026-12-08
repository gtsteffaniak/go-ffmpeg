package ops

import (
	"strings"

	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// HLSPipelineOptions configures remux/copy/transcode path selection.
type HLSPipelineOptions struct {
	// ForceVideoTranscode requires full video re-encode even when stream copy would work.
	ForceVideoTranscode bool
	MaxHeight           int
	// AllowAV1VideoCopy opts in to AV1 fMP4 stream copy when the client supports it.
	AllowAV1VideoCopy bool
}

// NeedsFullVideoTranscode reports whether video must be re-encoded.
func NeedsFullVideoTranscode(info probe.StreamInfo, opts HLSPipelineOptions) bool {
	if opts.ForceVideoTranscode {
		return true
	}
	if opts.MaxHeight > 0 && info.Height > opts.MaxHeight {
		return true
	}
	return !canCopyVideoCodec(info.VideoCodec, opts)
}

// UseVideoCopy selects video stream-copy with audio transcode.
func UseVideoCopy(info probe.StreamInfo, opts HLSPipelineOptions) bool {
	if !info.HasVideo || NeedsFullVideoTranscode(info, opts) {
		return false
	}
	audio := strings.ToLower(strings.TrimSpace(info.AudioCodec))
	return audio != "" && audio != "aac"
}

// CanFMP4StreamCopy reports whether remux to fMP4 is possible.
func CanFMP4StreamCopy(info probe.StreamInfo) bool {
	return canFMP4StreamCopy(info, HLSPipelineOptions{})
}

func canFMP4StreamCopy(info probe.StreamInfo, opts HLSPipelineOptions) bool {
	if !info.HasVideo || !canCopyVideoCodec(info.VideoCodec, opts) {
		return false
	}
	audio := strings.ToLower(info.AudioCodec)
	return audio == "" || audio == "aac"
}

// CanH264VideoCopy is true when H.264 can be stream-copied and only audio needs transcoding.
func CanH264VideoCopy(info probe.StreamInfo) bool {
	if !info.HasVideo || !isH264VideoCodec(info.VideoCodec) {
		return false
	}
	audio := strings.ToLower(strings.TrimSpace(info.AudioCodec))
	return audio != "" && audio != "aac"
}

func isH264VideoCodec(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "h264", "avc", "avc1":
		return true
	default:
		return strings.Contains(strings.ToLower(name), "h264")
	}
}

func canCopyVideoCodec(name string, opts HLSPipelineOptions) bool {
	return isH264VideoCodec(name) || (opts.AllowAV1VideoCopy && strings.EqualFold(strings.TrimSpace(name), "av1"))
}
