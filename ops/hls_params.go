package ops

import (
	"context"

	"github.com/gtsteffaniak/go-ffmpeg/encode"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// HLSSegmentParams holds resolved encode/remux settings for one HLS session.
type HLSSegmentParams struct {
	Remux     bool
	VideoCopy bool
	AudioCopy bool // Preserve audio while encoding video in VOD jobs.
	Decode    encode.VideoDecodeProfile
	Profile   encode.VideoProfile
	MaxHeight int
	GOP       int
	// InputVideoCodec is the probed source video codec (e.g. "hevc"). It selects fMP4
	// sample-entry tags on stream-copy paths and participates in cache fingerprints.
	InputVideoCodec string
	// OmitAudio drops audio from generated segments (cache fingerprint only when set).
	OmitAudio bool
	// InputStartTimeSec is the probed container start_time (added to media seeks for ffmpeg -ss).
	InputStartTimeSec float64
}

// HLSSegmentBuildInput describes remux/copy/transcode path selection for one file.
type HLSSegmentBuildInput struct {
	Info      probe.StreamInfo
	MaxHeight int
	Remux     bool
	VideoCopy bool
	AudioCopy bool // Preserve audio while encoding video in VOD jobs.
	// Profile and Decode are optional; safe defaults apply when transcode is required.
	Profile encode.VideoProfile
	Decode  encode.VideoDecodeProfile
}

// BuildHLSSegmentBuildInput derives remux/copy/transcode flags from stream info and pipeline options.
func BuildHLSSegmentBuildInput(info probe.StreamInfo, opts HLSPipelineOptions) HLSSegmentBuildInput {
	fullTranscode := NeedsFullVideoTranscode(info, opts)
	remux := canFMP4StreamCopy(info, opts) && !fullTranscode
	videoCopy := UseVideoCopy(info, opts)
	return HLSSegmentBuildInput{
		Info:      info,
		MaxHeight: opts.MaxHeight,
		Remux:     remux,
		VideoCopy: videoCopy,
		AudioCopy: fullTranscode && !opts.ForceVideoTranscode && (opts.MaxHeight <= 0 || info.Height <= opts.MaxHeight) &&
			info.HasAudio && opts.AudioSupported != nil && canCopyAudio(info, opts),
	}
}

// BuildHLSSegmentParamsFast assembles encode params without probing fps (GOP uses default).
func BuildHLSSegmentParamsFast(in HLSSegmentBuildInput, defaults OnDemandHLSDefaults) HLSSegmentParams {
	defaults = defaults.Normalized()
	params := HLSSegmentParams{
		Remux:             in.Remux,
		VideoCopy:         in.VideoCopy,
		AudioCopy:         in.AudioCopy,
		MaxHeight:         in.MaxHeight,
		GOP:               defaults.DefaultGOP,
		InputVideoCodec:   in.Info.VideoCodec,
		InputStartTimeSec: in.Info.StartTime,
	}
	if !in.Remux && !in.VideoCopy {
		params.Decode = in.Decode
		if encode.VideoDecodeProfileIsEmpty(params.Decode) {
			params.Decode = encode.HLSDecodeProfileForOnDemand(in.Info)
		}
		params.Profile = in.Profile
		if encode.VideoProfileIsEmpty(params.Profile) {
			params.Profile = encode.DefaultHLSVideoProfile(in.MaxHeight)
		}
	}
	return params
}

// BuildHLSSegmentParams resolves GOP from fps when probeFPS is true.
func BuildHLSSegmentParams(ctx context.Context, probeFPS func(context.Context, string) (float64, error), path string, in HLSSegmentBuildInput, defaults OnDemandHLSDefaults, doProbeFPS bool) (HLSSegmentParams, error) {
	params := BuildHLSSegmentParamsFast(in, defaults)
	if !doProbeFPS || params.Remux || params.VideoCopy || probeFPS == nil {
		return params, nil
	}
	defaults = defaults.Normalized()
	fps, err := probeFPS(ctx, path)
	if err != nil {
		fps = defaultHLSSegmentFPS
	}
	params.GOP = HLSSegmentGOP(fps, defaults)
	return params, nil
}
