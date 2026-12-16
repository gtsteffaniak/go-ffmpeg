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
	// Deprecated: use VideoSupported for new callers.
	AllowAV1VideoCopy bool
	// VideoSupported reports fMP4 support for this input video. Nil preserves
	// the H.264 default and AllowAV1VideoCopy. An explicit verdict overrides
	// both, subject to muxer, height and forced-encode constraints.
	VideoSupported *bool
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
	return !canRemuxAudio(info)
}

// CanFMP4StreamCopy reports whether remux to fMP4 is possible.
func CanFMP4StreamCopy(info probe.StreamInfo) bool {
	return canFMP4StreamCopy(info, HLSPipelineOptions{})
}

func canFMP4StreamCopy(info probe.StreamInfo, opts HLSPipelineOptions) bool {
	if !info.HasVideo || !canCopyVideoCodec(info.VideoCodec, opts) {
		return false
	}
	return canRemuxAudio(info)
}

// The explicit-cut muxer writes empty_moov before receiving packets.
// AC-3 and E-AC-3 need packet data to build their MP4 configuration.
// Keep the same AAC policy for every video codec, even on capable clients.
func canRemuxAudio(info probe.StreamInfo) bool {
	audio := strings.ToLower(strings.TrimSpace(info.AudioCodec))
	return audio == "aac" || (audio == "" && !info.HasAudio)
}

// CanH264VideoCopy is true when H.264 can be stream-copied and only audio needs transcoding.
func CanH264VideoCopy(info probe.StreamInfo) bool {
	if !info.HasVideo || !isH264VideoCodec(info.VideoCodec) {
		return false
	}
	return !canRemuxAudio(info)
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
	if opts.VideoSupported != nil {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "h264", "avc", "avc1", "hevc", "h265", "hvc1", "hev1", "av1", "vp9":
			return *opts.VideoSupported
		}
		return false
	}
	return isH264VideoCodec(name) || (opts.AllowAV1VideoCopy && strings.EqualFold(strings.TrimSpace(name), "av1"))
}
