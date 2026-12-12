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
	// Per-track fMP4 support for the probed input. A nil verdict preserves
	// the conservative H.264/AAC policy for clients without negotiation.
	VideoSupported *bool
	AudioSupported *bool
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
	return !canCopyAudio(info, opts)
}

// CanFMP4StreamCopy reports whether remux to fMP4 is possible.
func CanFMP4StreamCopy(info probe.StreamInfo) bool {
	return canFMP4StreamCopy(info, HLSPipelineOptions{})
}

func canFMP4StreamCopy(info probe.StreamInfo, opts HLSPipelineOptions) bool {
	if !info.HasVideo || !canCopyVideoCodec(info.VideoCodec, opts) {
		return false
	}
	return canCopyAudio(info, opts)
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
	if opts.VideoSupported == nil {
		return isH264VideoCodec(name)
	}
	// Browser support cannot enable a format outside the fMP4 muxer's
	// supported sample entries. Never take a codec or tag from the client.
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "h264", "avc", "avc1", "hevc", "h265", "hvc1", "hev1", "av1", "vp9":
		return *opts.VideoSupported
	}
	return false
}

func canCopyAudio(info probe.StreamInfo, opts HLSPipelineOptions) bool {
	audio := strings.ToLower(strings.TrimSpace(info.AudioCodec))
	if audio == "" {
		return !info.HasAudio
	}
	if opts.AudioSupported == nil {
		return audio == "aac"
	}
	switch audio {
	case "aac", "mp3", "ac3", "eac3", "opus", "flac":
		return *opts.AudioSupported
	}
	return false
}
