package ops

import "github.com/gtsteffaniak/go-ffmpeg/capabilities"

func init() {
	Register(probeStreamOp{})
	Register(getMediaDurationOp{})
	Register(getImageDimensionsOp{})
	Register(captureFrameOp{})
	Register(screenshotOp{})
	Register(videoPreviewOp{})
	Register(transcodeOp{})
	Register(segmentRecordOp{})
	Register(fmp4StreamCopyOp{})
	Register(fmp4TranscodeOp{})
	Register(hlsSegmentOp{})
	Register(hlsContinuousOp{})
	Register(hlsVODOp{})
	Register(timelapseCompileOp{})
	Register(concatMediaOp{})
	Register(extractSubtitleOp{})
	Register(convertHEICOp{})
	Register(detectSubtitlesOp{})
	Register(spriteSheetOp{})
	Register(detectMotionOp{})
	Register(extractAudioOp{})
	Register(downloadHLSOp{})
}

type probeStreamOp struct{}

func (probeStreamOp) Name() string { return "ProbeStream" }
func (probeStreamOp) Requirements() RequirementSet {
	return RequirementSet{Protocols: []string{"file", "tcp"}}
}

type getMediaDurationOp struct{}

func (getMediaDurationOp) Name() string { return "GetMediaDuration" }
func (getMediaDurationOp) Requirements() RequirementSet {
	return RequirementSet{Protocols: []string{"file"}}
}

type getImageDimensionsOp struct{}

func (getImageDimensionsOp) Name() string { return "GetImageDimensions" }
func (getImageDimensionsOp) Requirements() RequirementSet {
	return RequirementSet{Protocols: []string{"file"}}
}

func captureFrameRequirements() RequirementSet {
	return RequirementSet{
		Encoders:  []string{"mjpeg"},
		Filters:   []string{"scale"},
		Protocols: []string{"file", "tcp"},
	}
}

type captureFrameOp struct{}

func (captureFrameOp) Name() string                 { return "CaptureFrame" }
func (captureFrameOp) Requirements() RequirementSet { return captureFrameRequirements() }

type screenshotOp struct{}

func (screenshotOp) Name() string                 { return "Screenshot" }
func (screenshotOp) Requirements() RequirementSet { return captureFrameRequirements() }

// Deprecated: Screenshot is a thin wrapper over CaptureFrameFile.
func (screenshotOp) Deprecated() bool { return true }

type videoPreviewOp struct{}

func (videoPreviewOp) Name() string                 { return "VideoPreview" }
func (videoPreviewOp) Requirements() RequirementSet { return captureFrameRequirements() }

// Deprecated: VideoPreview is a thin wrapper over CaptureFrame.
func (videoPreviewOp) Deprecated() bool { return true }

type transcodeOp struct{}

func (transcodeOp) Name() string { return "Transcode" }
func (transcodeOp) Requirements() RequirementSet {
	return RequirementSet{NeedsEncode: true, MinProfile: capabilities.BuildFull}
}

type segmentRecordOp struct{}

func (segmentRecordOp) Name() string { return "SegmentRecord" }
func (segmentRecordOp) Requirements() RequirementSet {
	return RequirementSet{
		NeedsEncode: true,
		MinProfile:  capabilities.BuildFull,
		Filters:     []string{"segment"},
	}
}

type fmp4StreamCopyOp struct{}

func (fmp4StreamCopyOp) Name() string { return "FMP4StreamCopy" }
func (fmp4StreamCopyOp) Requirements() RequirementSet {
	return RequirementSet{Protocols: []string{"file", "tcp"}}
}

type fmp4TranscodeOp struct{}

func (fmp4TranscodeOp) Name() string { return "FMP4Transcode" }
func (fmp4TranscodeOp) Requirements() RequirementSet {
	return RequirementSet{NeedsEncode: true, MinProfile: capabilities.BuildFull, Protocols: []string{"file", "tcp"}}
}

type hlsSegmentOp struct{}

func (hlsSegmentOp) Name() string { return "HLSSegment" }
func (hlsSegmentOp) Requirements() RequirementSet {
	return RequirementSet{NeedsEncode: true, MinProfile: capabilities.BuildFull, Protocols: []string{"file", "tcp"}}
}

type hlsContinuousOp struct{}

func (hlsContinuousOp) Name() string { return "HLSContinuous" }
func (hlsContinuousOp) Requirements() RequirementSet {
	return RequirementSet{NeedsEncode: true, MinProfile: capabilities.BuildFull, Protocols: []string{"file", "tcp"}}
}

// hlsVODOp gates on-demand VOD segment jobs (remux, video-copy, and transcode).
type hlsVODOp struct{}

func (hlsVODOp) Name() string { return "HLSVOD" }
func (hlsVODOp) Requirements() RequirementSet {
	// Remux/video-copy modes must not require NeedsEncode; transcode validation is per-request.
	return RequirementSet{MinProfile: capabilities.BuildFull, Protocols: []string{"file", "tcp"}}
}

type timelapseCompileOp struct{}

func (timelapseCompileOp) Name() string { return "TimelapseCompile" }
func (timelapseCompileOp) Requirements() RequirementSet {
	return RequirementSet{
		NeedsEncode: true,
		MinProfile:  capabilities.BuildFull,
		Filters:     []string{"scale", "concat", "fps"},
	}
}

type concatMediaOp struct{}

func (concatMediaOp) Name() string { return "ConcatMedia" }
func (concatMediaOp) Requirements() RequirementSet {
	return RequirementSet{Protocols: []string{"file"}}
}

type extractSubtitleOp struct{}

func (extractSubtitleOp) Name() string { return "ExtractSubtitle" }
func (extractSubtitleOp) Requirements() RequirementSet {
	return RequirementSet{Protocols: []string{"file"}}
}

type convertHEICOp struct{}

func (convertHEICOp) Name() string { return "ConvertHEIC" }
func (convertHEICOp) Requirements() RequirementSet {
	return RequirementSet{
		Filters: []string{"scale", "tile", "transpose"},
	}
}

type detectSubtitlesOp struct{}

func (detectSubtitlesOp) Name() string { return "DetectSubtitles" }
func (detectSubtitlesOp) Requirements() RequirementSet {
	return RequirementSet{Protocols: []string{"file"}}
}

type spriteSheetOp struct{}

func (spriteSheetOp) Name() string { return "SpriteSheet" }
func (spriteSheetOp) Requirements() RequirementSet {
	return RequirementSet{
		Filters:   []string{"scale", "tile", "select"},
		Protocols: []string{"file", "tcp"},
	}
}

type detectMotionOp struct{}

func (detectMotionOp) Name() string                 { return "DetectMotion" }
func (detectMotionOp) Requirements() RequirementSet { return motionDetectRequirements() }

func motionDetectRequirements() RequirementSet {
	return RequirementSet{
		// crop is validated at runtime when a normalized ROI is set; full-frame analysis
		// does not need crop to be present.
		Filters:   []string{"fps", "scale", "format", "tblend", "signalstats", "metadata"},
		Protocols: []string{"file", "tcp"},
	}
}

type extractAudioOp struct{}

func (extractAudioOp) Name() string                 { return "ExtractAudio" }
func (extractAudioOp) Requirements() RequirementSet { return ExtractAudioRequirements() }

type downloadHLSOp struct{}

func (downloadHLSOp) Name() string                 { return "DownloadHLS" }
func (downloadHLSOp) Requirements() RequirementSet { return DownloadHLSRequirements() }
