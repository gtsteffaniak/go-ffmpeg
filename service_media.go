package ffmpeg

import (
	"context"

	"github.com/gtsteffaniak/go-ffmpeg/concurrency"
	"github.com/gtsteffaniak/go-ffmpeg/ops"
)

// ConcatMediaOptions configures ConcatMedia.
type ConcatMediaOptions = ops.ConcatMediaOptions

// ConcatPlan describes the strategy ConcatMedia chose (copy or re-encode).
type ConcatPlan = ops.ConcatPlan

// SegmentPlan describes the strategy SegmentRecord chose for video and audio.
type SegmentPlan = ops.SegmentPlan

// RecordMode states the intent for video in SegmentRecord.
type RecordMode = ops.RecordMode

// Recording modes for SegmentRecordOptions.Mode.
const (
	RecordTranscode = ops.RecordTranscode
	RecordCopy      = ops.RecordCopy
	RecordAuto      = ops.RecordAuto
)

// ConcatMedia joins inputs into OutputPath. It stream-copies when the inputs are
// interchangeable and re-encodes otherwise; the returned plan says which and why.
func (s *Service) ConcatMedia(ctx context.Context, opts ConcatMediaOptions) (ConcatPlan, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return ConcatPlan{}, err
	}
	if err := s.require("ConcatMedia"); err != nil {
		return ConcatPlan{}, err
	}
	// The profile only matters when the plan may re-encode.
	if opts.FPS > 0 || (opts.Width > 0 && opts.Height > 0) {
		if err := s.ValidateVideoProfile(opts.Profile); err != nil {
			return ConcatPlan{}, err
		}
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	var plan ConcatPlan
	err := s.runWithClass(ctx, concurrency.SlotEncode, "", func() error {
		var runErr error
		plan, runErr = ops.ConcatMedia(ctx, s.runner, caps, opts)
		return wrapOp("ConcatMedia", ErrEncodeFailed, runErr)
	})
	return plan, err
}

// ExtractAudioOptions configures ExtractAudio.
type ExtractAudioOptions = ops.ExtractAudioOptions

// ExtractAudioPlan describes the strategy ExtractAudio chose.
type ExtractAudioPlan = ops.ExtractAudioPlan

// AudioCodecMode selects copy vs re-encode for ExtractAudio.
type AudioCodecMode = ops.AudioCodecMode

// Audio extraction modes for ExtractAudioOptions.Mode.
const (
	AudioModeAuto = ops.AudioModeAuto
	AudioModeCopy = ops.AudioModeCopy
	AudioModeAAC  = ops.AudioModeAAC
	AudioModeMP3  = ops.AudioModeMP3
	AudioModeOpus = ops.AudioModeOpus
	AudioModeFLAC = ops.AudioModeFLAC
)

// ExtractAudio extracts the first audio stream to OutputPath. It
// stream-copies when the source codec already matches the target and no
// resample is requested, otherwise it re-encodes; the returned plan says
// which and why.
func (s *Service) ExtractAudio(ctx context.Context, opts ExtractAudioOptions) (ExtractAudioPlan, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return ExtractAudioPlan{}, err
	}
	if err := s.require("ExtractAudio"); err != nil {
		return ExtractAudioPlan{}, err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return ExtractAudioPlan{}, err
	}
	if err := ops.ValidateExtractAudioOptions(opts); err != nil {
		return ExtractAudioPlan{}, err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	var plan ExtractAudioPlan
	err := s.runWithClass(ctx, concurrency.SlotEncode, opts.Input.URL, func() error {
		var runErr error
		plan, runErr = ops.ExtractAudio(ctx, s.runner, caps, opts)
		return wrapOp("ExtractAudio", ErrEncodeFailed, runErr)
	})
	return plan, err
}

// DownloadHLSOptions configures DownloadHLS.
type DownloadHLSOptions = ops.DownloadHLSOptions

// DownloadHLSResult reports a DownloadHLS archive.
type DownloadHLSResult = ops.DownloadHLSResult

// DownloadHLS archives a complete HLS VOD playlist (master or media) to a
// single file: segments are fetched with bounded concurrency and retries,
// then joined. Live playlists without #EXT-X-ENDLIST are rejected.
func (s *Service) DownloadHLS(ctx context.Context, opts DownloadHLSOptions) (DownloadHLSResult, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return DownloadHLSResult{}, err
	}
	if err := s.require("DownloadHLS"); err != nil {
		return DownloadHLSResult{}, err
	}
	if err := ops.ValidateDownloadHLSOptions(opts); err != nil {
		return DownloadHLSResult{}, err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	var res DownloadHLSResult
	err := s.runWithClass(ctx, concurrency.SlotEncode, opts.PlaylistURL, func() error {
		var runErr error
		res, runErr = ops.DownloadHLS(ctx, s.runner, caps, opts)
		return wrapOp("DownloadHLS", ErrEncodeFailed, runErr)
	})
	return res, err
}
