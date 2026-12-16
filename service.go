package ffmpeg

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	"github.com/gtsteffaniak/go-ffmpeg/concurrency"
	"github.com/gtsteffaniak/go-ffmpeg/encode"
	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/ops"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// Service is the main entry point for ffmpeg operations.
type Service struct {
	cfg      Config
	runner   *ffexec.Runner
	caps     *capabilities.Capabilities
	resolver *encode.Resolver
	limiter  *concurrency.Limiter
	detectMu sync.Mutex
	mu       sync.RWMutex
	// detectTried, detectErr and detectRuns cache the first detection outcome (guarded by mu).
	detectTried bool
	detectErr   error
	detectRuns  int
}

// New creates and optionally detects a Service.
func New(ctx context.Context, cfg Config) (*Service, error) {
	cfg = cfg.withDefaults()
	ffmpegPath, ffprobePath, err := ffexec.ResolvePair(cfg.FFmpegPath, cfg.FFprobePath)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBinaryNotFound, err)
	}
	s := &Service{
		cfg: cfg,
		runner: &ffexec.Runner{
			FFmpegPath:        ffmpegPath,
			FFprobePath:       ffprobePath,
			VerboseFFmpeg:     cfg.VerboseFFmpeg,
			ProtocolWhitelist: cfg.ProtocolWhitelist,
		},
		limiter: concurrency.NewLimiter(cfg.Concurrency),
	}
	if *cfg.DetectOnInit {
		if err := s.Reload(ctx); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Reload re-runs capability detection.
func (s *Service) Reload(ctx context.Context) error {
	s.mu.Lock()
	s.detectRuns++
	s.mu.Unlock()
	dctx, cancel := context.WithTimeout(ctx, s.cfg.DetectTimeout)
	defer cancel()

	detectOpts, err := s.buildDetectOptions()
	if err != nil {
		return err
	}
	caps, err := capabilities.Detect(dctx, s.runner, detectOpts)
	if err != nil {
		return err
	}
	if err := checkMinVersion(caps, s.cfg.MinVersion); err != nil {
		return err
	}
	ops.EvaluateOps(caps)
	log := WithGroup(s.cfg.Logger, "ffmpeg")
	log.Info(caps.SummaryLine())
	if line, warn := caps.HardwareSupportSummary(); line != "" {
		if warn {
			log.Warn(line)
		} else {
			log.Info(line)
		}
	}
	for _, line := range caps.VulkanProbeWarnLines() {
		log.Warn(line)
	}
	report := caps.ReportString()
	for _, line := range splitLines(report) {
		log.Debug(line)
	}

	s.mu.Lock()
	s.caps = caps
	s.resolver = encode.NewResolver(caps)
	s.mu.Unlock()
	return nil
}

func splitLines(s string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// Capabilities returns a copy of the detected capability matrix.
func (s *Service) Capabilities() *capabilities.Capabilities {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.caps == nil {
		return nil
	}
	return s.caps.Clone()
}

// SupportedOps returns enabled operation names.
func (s *Service) SupportedOps() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.caps == nil {
		return nil
	}
	return append([]string(nil), s.caps.EnabledOps...)
}

// Acquire waits for a concurrency slot. When class is omitted, SlotDecode is used.
// Service methods acquire slots automatically — do not call Acquire before them.
func (s *Service) Acquire(ctx context.Context, class ...SlotClass) error {
	c := SlotDecode
	if len(class) > 0 {
		c = class[0]
	}
	return s.limiter.Acquire(ctx, c)
}

// Release frees a slot acquired with Acquire. When class is omitted, SlotDecode is used.
func (s *Service) Release(class ...SlotClass) {
	c := SlotDecode
	if len(class) > 0 {
		c = class[0]
	}
	s.limiter.Release(c)
}

func (s *Service) require(opName string) error {
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	if caps == nil {
		return ErrNotDetected
	}
	for _, op := range ops.All() {
		if op.Name() == opName {
			ok, reasons := ops.Supported(op, caps)
			if !ok {
				return &UnsupportedError{Op: opName, Reasons: reasons}
			}
			return nil
		}
	}
	return nil
}

// Logger returns the configured logger for this service.
func (s *Service) Logger() Logger { return s.cfg.Logger }

// FFmpegPath returns the resolved ffmpeg binary path.
func (s *Service) FFmpegPath() string { return s.runner.FFmpegPath }

// FFprobePath returns the resolved ffprobe binary path.
func (s *Service) FFprobePath() string { return s.runner.FFprobePath }

// ProbeStreamOptions is re-exported probe configuration.
type ProbeStreamOptions = probe.ProbeStreamOptions

// StreamInfo is re-exported probe result.
type StreamInfo = probe.StreamInfo

// StreamType is re-exported.
type StreamType = probe.StreamType

const (
	StreamFile = probe.StreamFile
	StreamRTSP = probe.StreamRTSP
	StreamHLS  = probe.StreamHLS
	StreamHTTP = probe.StreamHTTP
)

// validateInputHeaders rejects injectable HTTP header values on any
// InputSource-bearing options before ffmpeg argv is built.
func (s *Service) validateInputHeaders(in InputSource) error {
	return probe.ValidateHTTPHeaders(in.UserAgent, in.Headers)
}

// ProbeStream validates and probes a stream URL.
func (s *Service) ProbeStream(ctx context.Context, opts ProbeStreamOptions) (StreamInfo, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return StreamInfo{}, err
	}
	if err := s.require("ProbeStream"); err != nil {
		return StreamInfo{}, err
	}
	if err := probe.ValidateHTTPHeaders(opts.UserAgent, opts.Headers); err != nil {
		return StreamInfo{}, err
	}
	var info StreamInfo
	err := s.runWithClass(ctx, concurrency.SlotProbe, opts.URL, func() error {
		var probeErr error
		info, probeErr = probe.ProbeStream(ctx, s.runner, opts)
		return probeErr
	})
	if err != nil {
		stderr := info.Message
		if stderr == "" {
			stderr = stderrFromErr(err)
		}
		return info, wrapOpWithStderr("ProbeStream", ErrProbeFailed, err, stderr)
	}
	return info, nil
}

// GetMediaDuration returns duration in seconds for a media file.
func (s *Service) GetMediaDuration(ctx context.Context, path string) (float64, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return 0, err
	}
	if err := s.require("GetMediaDuration"); err != nil {
		return 0, err
	}
	var dur float64
	err := s.runWithClass(ctx, concurrency.SlotProbe, path, func() error {
		var probeErr error
		dur, probeErr = probe.GetMediaDuration(ctx, s.runner, path)
		return probeErr
	})
	return dur, err
}

// GetImageDimensions returns image/video dimensions.
func (s *Service) GetImageDimensions(ctx context.Context, path string) (width, height int, err error) {
	if err := s.ensureDetected(ctx); err != nil {
		return 0, 0, err
	}
	if err := s.require("GetImageDimensions"); err != nil {
		return 0, 0, err
	}
	err = s.runWithClass(ctx, concurrency.SlotProbe, path, func() error {
		var probeErr error
		width, height, probeErr = probe.GetImageDimensions(ctx, s.runner, path)
		return probeErr
	})
	return width, height, err
}

// ScreenshotOptions configures screenshot capture.
type ScreenshotOptions = ops.ScreenshotOptions

// InputSource describes ffmpeg input.
type InputSource = ops.InputSource

// Screenshot captures a single frame to a file.
//
// Deprecated: use CaptureFrameFile.
func (s *Service) Screenshot(ctx context.Context, opts ScreenshotOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("Screenshot"); err != nil {
		return err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return err
	}
	return s.runWithClass(ctx, concurrency.SlotDecode, opts.Input.URL, func() error {
		return wrapOp("Screenshot", ErrEncodeFailed, ops.Screenshot(ctx, s.runner, opts))
	})
}

// CaptureAccuracy controls frame capture seek accuracy (fast keyframe vs exact).
type CaptureAccuracy = ops.CaptureAccuracy

const (
	CaptureFast  = ops.CaptureFast
	CaptureExact = ops.CaptureExact
)

// CaptureDefaultLightProbeSize is the default ffmpeg -probesize for lightweight capture.
const CaptureDefaultLightProbeSize = ops.CaptureDefaultLightProbeSize

// CaptureDefaultLightAnalyzeDuration is the default ffmpeg -analyzeduration (µs) for lightweight capture.
const CaptureDefaultLightAnalyzeDuration = ops.CaptureDefaultLightAnalyzeDuration

// CaptureLightProbe optionally overrides lightweight input probing for frame capture.
type CaptureLightProbe = ops.CaptureLightProbe

// SpriteFormat identifies sprite sheet still encoding.
type SpriteFormat = ops.SpriteFormat

const (
	SpriteFormatJPEG = ops.SpriteFormatJPEG
	SpriteFormatWebP = ops.SpriteFormatWebP
)

// SpriteSheetOptions configures tiled thumbnail sprite generation.
type SpriteSheetOptions = ops.SpriteSheetOptions

// SpriteSheetResult describes a generated sprite sheet.
type SpriteSheetResult = ops.SpriteSheetResult

// SpriteSheetCapabilities reports hardware decode availability for sprite jobs.
type SpriteSheetCapabilities = ops.SpriteSheetCapabilities

// SpriteSheetCapabilities returns decode paths hosts can use to gate sprite features.
func (s *Service) SpriteSheetCapabilities() SpriteSheetCapabilities {
	if err := s.ensureDetected(context.Background()); err != nil {
		return SpriteSheetCapabilities{}
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	return ops.SpriteSheetCapabilitiesFrom(caps)
}

// SpriteSheet builds a JPEG/WebP sprite sheet (and optional WebVTT) in one ffmpeg process.
func (s *Service) SpriteSheet(ctx context.Context, opts SpriteSheetOptions) (SpriteSheetResult, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return SpriteSheetResult{}, err
	}
	if err := s.require("SpriteSheet"); err != nil {
		return SpriteSheetResult{}, err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	var result SpriteSheetResult
	err := s.runWithClass(ctx, concurrency.SlotDecode, opts.Input.URL, func() error {
		var opErr error
		result, opErr = ops.SpriteSheet(ctx, s.runner, caps, opts)
		if opErr != nil {
			return wrapOp("SpriteSheet", ErrEncodeFailed, opErr)
		}
		return nil
	})
	return result, err
}

// PreviewOptions configures video preview generation.
type PreviewOptions = ops.PreviewOptions

// ScaleMode controls preview frame scaling.
type ScaleMode = ops.ScaleMode

const (
	ScaleFit  = ops.ScaleFit
	ScaleFill = ops.ScaleFill
)

// VideoPreview writes an MJPEG preview frame to w.
//
// Deprecated: use CaptureFrame.
func (s *Service) VideoPreview(ctx context.Context, w io.Writer, opts PreviewOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("VideoPreview"); err != nil {
		return err
	}

	var dur float64
	if opts.DurationSec > 0 {
		dur = opts.DurationSec
	} else if ops.PreviewNeedsDurationProbe(opts) {
		err := s.runWithClass(ctx, concurrency.SlotProbe, opts.Input, func() error {
			var probeErr error
			dur, probeErr = probe.GetMediaDuration(ctx, s.runner, opts.Input)
			return probeErr
		})
		if err != nil {
			return err
		}
	}

	seekSec := ops.ResolvePreviewSeekSec(dur, opts)
	return s.runWithClass(ctx, concurrency.SlotDecode, opts.Input, func() error {
		return ops.VideoPreviewFrame(ctx, s.runner, w, opts, seekSec)
	})
}

// VideoProfile configures transcoding.
type VideoProfile = encode.VideoProfile

// Video codec constants for VideoProfile.Codec.
const (
	CodecH264 = encode.CodecH264
	CodecHEVC = encode.CodecHEVC
	CodecAV1  = encode.CodecAV1
	CodecVP9  = encode.CodecVP9
	CodecCopy = encode.CodecCopy
)

// VideoDecodeProfile configures input-side hardware decode.
type VideoDecodeProfile = encode.VideoDecodeProfile

// EncodeOption describes one cached encode path.
type EncodeOption = capabilities.EncodeOption

// DecodeOption describes one cached decode path.
type DecodeOption = capabilities.DecodeOption

// AccelType identifies a hardware acceleration backend.
type AccelType = capabilities.AccelType

const (
	AccelNVENC        = capabilities.AccelNVENC
	AccelAMF          = capabilities.AccelAMF
	AccelQSV          = capabilities.AccelQSV
	AccelVAAPI        = capabilities.AccelVAAPI
	AccelD3D12        = capabilities.AccelD3D12
	AccelVideoToolbox = capabilities.AccelVideoToolbox
	AccelNone         = capabilities.AccelNone
)

// HierarchyForPlatform returns platform-specific encoder preference order.
func HierarchyForPlatform(plat capabilities.PlatformInfo) []capabilities.AccelType {
	return capabilities.HierarchyForPlatform(plat)
}

// EncoderPreference selects backend priority when EncoderHierarchy is unset.
type EncoderPreference = capabilities.EncoderPreference

const (
	// EncoderPreferencePowerSave matches the platform iGPU-first default (VAAPI on Linux, QSV on Windows).
	EncoderPreferencePowerSave = capabilities.EncoderPreferencePowerSave
	// EncoderPreferencePerformance prefers discrete GPU backends (NVENC before VAAPI on Linux).
	EncoderPreferencePerformance = capabilities.EncoderPreferencePerformance
)

// ParseEncoderPreference parses Config.EncoderPreference values.
func ParseEncoderPreference(s string) (EncoderPreference, error) {
	return capabilities.ParseEncoderPreference(s)
}

// HierarchyForPowerSave returns the power-saving encoder order for a platform.
func HierarchyForPowerSave(plat capabilities.PlatformInfo) []capabilities.AccelType {
	return capabilities.HierarchyForPowerSave(plat)
}

// HierarchyForPerformance returns the discrete-GPU-first encoder order for a platform.
func HierarchyForPerformance(plat capabilities.PlatformInfo) []capabilities.AccelType {
	return capabilities.HierarchyForPerformance(plat)
}

// TranscodeOptions configures transcoding.
type TranscodeOptions = ops.TranscodeOptions

// Transcode re-encodes media to a new file.
func (s *Service) Transcode(ctx context.Context, opts TranscodeOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("Transcode"); err != nil {
		return err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return err
	}
	if err := s.ValidateVideoProfile(opts.Profile); err != nil {
		return err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	return s.runWithClass(ctx, concurrency.SlotEncode, opts.Input.URL, func() error {
		return wrapOp("Transcode", ErrEncodeFailed, ops.Transcode(ctx, s.runner, caps, opts))
	})
}

// SegmentRecordOptions configures segmented recording.
type SegmentRecordOptions = ops.SegmentRecordOptions

// SegmentRecord records input into segmented MP4 files.
func (s *Service) SegmentRecord(ctx context.Context, opts SegmentRecordOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("SegmentRecord"); err != nil {
		return err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return err
	}
	if err := s.ValidateVideoProfile(opts.Profile); err != nil {
		return err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	return s.runWithClass(ctx, concurrency.SlotEncode, opts.Input.URL, func() error {
		return wrapOp("SegmentRecord", ErrEncodeFailed, ops.SegmentRecord(ctx, s.runner, caps, opts))
	})
}

// FMP4StreamCopyOptions configures live fMP4 streaming.
type FMP4StreamCopyOptions = ops.FMP4StreamCopyOptions

// FMP4StreamCopy streams fragmented MP4 to w.
func (s *Service) FMP4StreamCopy(ctx context.Context, w io.Writer, opts FMP4StreamCopyOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("FMP4StreamCopy"); err != nil {
		return err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return err
	}
	return s.runWithClass(ctx, concurrency.SlotDecode, opts.Input.URL, func() error {
		return wrapOp("FMP4StreamCopy", ErrEncodeFailed, ops.FMP4StreamCopy(ctx, s.runner, w, opts))
	})
}

// FMP4TranscodeOptions configures live fMP4 transcoding.
type FMP4TranscodeOptions = ops.FMP4TranscodeOptions

// FMP4Transcode re-encodes input to fragmented MP4 on w.
func (s *Service) FMP4Transcode(ctx context.Context, w io.Writer, opts FMP4TranscodeOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("FMP4Transcode"); err != nil {
		return err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return err
	}
	if err := s.ValidateVideoProfile(opts.Profile); err != nil {
		return err
	}
	if err := s.ValidateVideoDecodeProfile(opts.Decode); err != nil {
		return err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	return s.runWithClass(ctx, concurrency.SlotEncode, opts.Input.URL, func() error {
		return wrapOp("FMP4Transcode", ErrEncodeFailed, ops.FMP4Transcode(ctx, s.runner, caps, w, opts))
	})
}

// HLSSegmentOptions configures on-demand fMP4 HLS segment generation.
type HLSSegmentOptions = ops.HLSSegmentOptions

// HLSContinuousOptions configures a long-running ffmpeg -f hls job.
type HLSContinuousOptions = ops.HLSContinuousOptions

// HLSContinuousJob runs ffmpeg until EOF or cancellation.
type HLSContinuousJob = ops.HLSContinuousJob

// ContinuousJobStatus is the published state of a continuous HLS generation
// (job.json on disk): the effective media start and produced coverage.
type ContinuousJobStatus = ops.ContinuousJobStatus

// ReadContinuousJobStatus loads job.json from a generation directory.
func ReadContinuousJobStatus(outDir string) (ContinuousJobStatus, error) {
	return ops.ReadContinuousJobStatus(outDir)
}

// HLSContinuousPacing selects input read pacing for a continuous HLS job.
type HLSContinuousPacing = ops.HLSContinuousPacing

const (
	HLSContinuousCacheFill            = ops.HLSContinuousCacheFill
	HLSContinuousLivePaced            = ops.HLSContinuousLivePaced
	HLSContinuousRemuxSegmentDeletion = ops.HLSContinuousRemuxSegmentDeletion
)

// HLSSegmentParams holds resolved encode/remux settings for one HLS session.
type HLSSegmentParams = ops.HLSSegmentParams

// HLSSegmentBuildInput describes remux/copy/transcode path selection for one file.
type HLSSegmentBuildInput = ops.HLSSegmentBuildInput

// OnDemandHLSDefaults holds segment timing defaults for on-demand HLS.
type OnDemandHLSDefaults = ops.OnDemandHLSDefaults

// HLSPipelineOptions configures remux/copy/transcode path selection.
type HLSPipelineOptions = ops.HLSPipelineOptions

// HLSCacheIdentity describes inputs for a stable on-demand HLS disk cache key.
type HLSCacheIdentity = ops.HLSCacheIdentity

// HLSCacheFingerprint returns a stable directory name for a transcode cache entry.
func HLSCacheFingerprint(id HLSCacheIdentity) string {
	return ops.HLSCacheFingerprint(id)
}

// HLSCacheSchemaVersion returns the active fingerprint schema version.
func HLSCacheSchemaVersion() string {
	return ops.HLSCacheSchemaVersion()
}

const (
	DefaultHLSSegmentDurationSec = ops.DefaultHLSSegmentDurationSec

	HLSVODInitFilename         = ops.HLSVODInitFilename
	HLSVODSegmentSubdir        = ops.HLSVODSegmentSubdir
	HLSVODSegmentNamePattern   = ops.HLSVODSegmentNamePattern
	HLSVODInternalPlaylistName = ops.HLSVODInternalPlaylistName
)

// VODSegmentList describes segment starts/durations for a synthetic VOD playlist (Model A).
type VODSegmentList = ops.VODSegmentList

// VODPlaylistOptions configures URIs in BuildVODPlaylist.
type VODPlaylistOptions = ops.VODPlaylistOptions

// HLSVODJobOptions configures StartHLSVODSegmentJob.
type HLSVODJobOptions = ops.HLSVODJobOptions

// HLSVODSegmentJob runs a forward VOD segment encode job.
type HLSVODSegmentJob = ops.HLSVODSegmentJob

// BuildVODSegmentListFixedGrid plans equal segments for full transcode.
func BuildVODSegmentListFixedGrid(mediaDurationSec, segmentSec float64) VODSegmentList {
	return ops.BuildVODSegmentListFixedGrid(mediaDurationSec, segmentSec)
}

// BuildVODSegmentListKeyframe plans remux/video-copy segments using ffmpeg's cumulative
// hls_time targets (segmentSec × index) with each cut at the next video keyframe.
func BuildVODSegmentListKeyframe(mediaDurationSec, segmentSec, startTimeSec float64, keyframes []float64) VODSegmentList {
	return ops.BuildVODSegmentListKeyframe(mediaDurationSec, segmentSec, startTimeSec, keyframes)
}

// BuildVODSegmentList selects fixed-grid or keyframe mode from keyframes.
func BuildVODSegmentList(mediaDurationSec, segmentSec, startTimeSec float64, keyframes []float64) VODSegmentList {
	return ops.BuildVODSegmentList(mediaDurationSec, segmentSec, startTimeSec, keyframes)
}

// SegmentIndexForTime maps playlist time to segment index and start time.
func SegmentIndexForTime(timeSec float64, starts []float64) (index int, startSec float64) {
	return ops.SegmentIndexForTime(timeSec, starts)
}

// DefaultVODPlaylistOptions returns standard init/segment URIs for BuildVODPlaylist.
func DefaultVODPlaylistOptions() VODPlaylistOptions {
	return ops.DefaultVODPlaylistOptions()
}

// VODTargetDurationSec computes #EXT-X-TARGETDURATION from segment durations.
func VODTargetDurationSec(durations []float64) int {
	return ops.VODTargetDurationSec(durations)
}

// BuildVODPlaylist renders a complete VOD media playlist for Model A.
func BuildVODPlaylist(list VODSegmentList, opts VODPlaylistOptions) string {
	return ops.BuildVODPlaylist(list, opts)
}

// HLSVODSegmentPath returns the path to segment index under a job directory.
func HLSVODSegmentPath(outDir string, index int) string {
	return ops.HLSVODSegmentPath(outDir, index)
}

// HLSVODInitPath returns the path to init.m4s under a job directory.
func HLSVODInitPath(outDir string) string {
	return ops.HLSVODInitPath(outDir)
}

// HLSVODSegmentReady reports whether a segment file is publishable (see docs/hls-vod-contract.md).
func HLSVODSegmentReady(path string) (bool, error) {
	return ops.HLSVODSegmentReady(path)
}

// HLSVODSegmentBytesReady validates segment bytes for serving.
func HLSVODSegmentBytesReady(data []byte) bool {
	return ops.HLSVODSegmentBytesReady(data)
}

// HLSVODSegmentReadyAfter reports readiness for index when the encode head has advanced.
func HLSVODSegmentReadyAfter(outDir string, index int) (bool, error) {
	return ops.HLSVODSegmentReadyAfter(outDir, index)
}

// HLSVODOpenReadySegment opens a publishable segment file for serving (caller closes).
func HLSVODOpenReadySegment(path string) (*os.File, bool, error) {
	return ops.HLSVODOpenReadySegment(path)
}

// HLSVODSegmentAction is the serve/wait/restart decision for on-demand VOD segments.
type HLSVODSegmentAction = ops.HLSVODSegmentAction

// HLSVODActionServe, HLSVODActionWait, and HLSVODActionRestart are HLSVODSegmentAction values.
const (
	HLSVODActionServe   = ops.HLSVODActionServe
	HLSVODActionWait    = ops.HLSVODActionWait
	HLSVODActionRestart = ops.HLSVODActionRestart
)

// HLSVODJobView snapshots the active encode job for segment decisions.
type HLSVODJobView = ops.HLSVODJobView

// HLSVODDecisionConfig tunes wait/restart thresholds (see docs/hls-vod-contract.md).
type HLSVODDecisionConfig = ops.HLSVODDecisionConfig

// DefaultHLSVODForwardGapSec is the default forward wait window before restarting (24s media).
const DefaultHLSVODForwardGapSec = ops.DefaultHLSVODForwardGapSec

// HLSVODMaxWaitSegmentGap returns how many segment indices ahead of the encode head may wait.
func HLSVODMaxWaitSegmentGap(segmentSec, gapMediaSec float64) int {
	return ops.HLSVODMaxWaitSegmentGap(segmentSec, gapMediaSec)
}

// DecideHLSVODSegmentAction implements Jellyfin-style serve/wait/restart rules.
func DecideHLSVODSegmentAction(cfg HLSVODDecisionConfig, job HLSVODJobView, k int, ready bool) HLSVODSegmentAction {
	return ops.DecideHLSVODSegmentAction(cfg, job, k, ready)
}

// VODCopySegmentCutTimesRel returns rebased -segment_times for aligned copy restarts.
func VODCopySegmentCutTimesRel(list VODSegmentList, keyframeSeekSec float64, startIndex int) []float64 {
	return ops.VODCopySegmentCutTimesRel(list, keyframeSeekSec, startIndex)
}

// HLSVODSession coordinates wait/restart for one on-disk VOD cache directory.
type HLSVODSession = ops.HLSVODSession

// HLSVODSessionOptions configures HLSVODSession.
type HLSVODSessionOptions = ops.HLSVODSessionOptions

// NewHLSVODSession returns a DynamicHls-style session for a cache directory.
func NewHLSVODSession(opts HLSVODSessionOptions) *HLSVODSession {
	return ops.NewHLSVODSession(opts)
}

// HLSVODExplicitCopySegmentReady reports readiness for explicit-cut copy jobs.
func HLSVODExplicitCopySegmentReady(outDir string, index int, jobRunning bool) (bool, error) {
	return ops.HLSVODExplicitCopySegmentReady(outDir, index, jobRunning)
}

// HLSVODOpenReadyExplicitCopySegment opens a publishable explicit-cut copy segment.
func HLSVODOpenReadyExplicitCopySegment(outDir string, index int, jobRunning bool) (*os.File, bool, error) {
	return ops.HLSVODOpenReadyExplicitCopySegment(outDir, index, jobRunning)
}

// DefaultOnDemandHLSDefaults returns on-demand segment defaults.
func DefaultOnDemandHLSDefaults() OnDemandHLSDefaults {
	return ops.DefaultOnDemandHLSDefaults()
}

// HLSDecodeProfileForOnDemand selects input decode for short on-demand HLS segments.
func HLSDecodeProfileForOnDemand(info StreamInfo) VideoDecodeProfile {
	return encode.HLSDecodeProfileForOnDemand(info)
}

// DefaultHLSVideoProfile returns safe H.264 transcode defaults when the caller
// does not supply encode settings.
func DefaultHLSVideoProfile(maxHeight int) VideoProfile {
	return encode.DefaultHLSVideoProfile(maxHeight)
}

// SanitizeHLSKeyframes filters spurious keyframe probes.
func SanitizeHLSKeyframes(keyframes []float64, durationSec float64) []float64 {
	return ops.SanitizeHLSKeyframes(keyframes, durationSec)
}

// HLSMediaTimelineDuration converts format duration to a 0-based media timeline length.
func HLSMediaTimelineDuration(durationSec, startTimeSec float64) float64 {
	return ops.HLSMediaTimelineDuration(durationSec, startTimeSec)
}

// NormalizeHLSKeyframeTimes rebases keyframe times onto a 0-based media timeline.
func NormalizeHLSKeyframeTimes(keyframes []float64, startTimeSec float64) []float64 {
	return ops.NormalizeHLSKeyframeTimes(keyframes, startTimeSec)
}

// HLSInputSeekSec maps a media-timeline position to an ffmpeg input -ss value.
func HLSInputSeekSec(mediaSec, startTimeSec float64) float64 {
	return ops.HLSInputSeekSec(mediaSec, startTimeSec)
}

// PrepareHLSMediaTimeline normalizes keyframes and duration for HLS segment planning.
func PrepareHLSMediaTimeline(keyframes []float64, durationSec, startTimeSec float64) (sanitizedKeyframes []float64, mediaDurationSec float64) {
	return ops.PrepareHLSMediaTimeline(keyframes, durationSec, startTimeSec)
}

// BuildHLSSegmentTimeline returns segment start times and durations.
func BuildHLSSegmentTimeline(durationSec float64, keyframes []float64, segmentDurationSec float64, startTimeSec float64) (starts, durations []float64) {
	return ops.BuildHLSSegmentTimeline(durationSec, keyframes, segmentDurationSec, startTimeSec)
}

// KeyframeSeekBefore returns the largest keyframe time <= sec.
func KeyframeSeekBefore(keyframes []float64, sec float64) float64 {
	return ops.KeyframeSeekBefore(keyframes, sec)
}

// BuildHLSSegmentOptions builds segment options for segment index n.
func BuildHLSSegmentOptions(path string, index int, params HLSSegmentParams, starts, durations []float64, keyframeTimeline bool, keyframeSeekTimes []float64, segmentDurationSec float64) HLSSegmentOptions {
	return ops.BuildHLSSegmentOptions(path, index, params, starts, durations, keyframeTimeline, keyframeSeekTimes, segmentDurationSec)
}

// BuildHLSSegmentBuildInput derives remux/copy/transcode flags.
func BuildHLSSegmentBuildInput(info StreamInfo, opts HLSPipelineOptions) HLSSegmentBuildInput {
	return ops.BuildHLSSegmentBuildInput(info, opts)
}

// BuildHLSSegmentParamsFast assembles encode params without probing fps.
func BuildHLSSegmentParamsFast(in HLSSegmentBuildInput, defaults OnDemandHLSDefaults) HLSSegmentParams {
	return ops.BuildHLSSegmentParamsFast(in, defaults)
}

// NeedsFullVideoTranscode reports whether video must be re-encoded.
func NeedsFullVideoTranscode(info StreamInfo, opts HLSPipelineOptions) bool {
	return ops.NeedsFullVideoTranscode(info, opts)
}

// UseVideoCopy selects H.264 stream-copy with audio transcode.
func UseVideoCopy(info StreamInfo, opts HLSPipelineOptions) bool {
	return ops.UseVideoCopy(info, opts)
}

// HLSSegmentGOP returns GOP size from fps and on-demand defaults.
func HLSSegmentGOP(fps float64, defaults OnDemandHLSDefaults) int {
	return ops.HLSSegmentGOP(fps, defaults)
}

// CanFMP4StreamCopy reports whether remux to fMP4 is possible.
func CanFMP4StreamCopy(info StreamInfo) bool {
	return ops.CanFMP4StreamCopy(info)
}

// CanH264VideoCopy is true when H.264 can be stream-copied with audio transcode.
func CanH264VideoCopy(info StreamInfo) bool {
	return ops.CanH264VideoCopy(info)
}

// ProbeFile probes a local media file.
func (s *Service) ProbeFile(ctx context.Context, path string) (StreamInfo, error) {
	return s.ProbeStream(ctx, ProbeStreamOptions{URL: path, StreamType: probe.StreamFile})
}

// BuildHLSSegmentParams resolves GOP from fps when probeFPS is true.
func (s *Service) BuildHLSSegmentParams(ctx context.Context, path string, in HLSSegmentBuildInput, defaults OnDemandHLSDefaults, probeFPS bool) (HLSSegmentParams, error) {
	return ops.BuildHLSSegmentParams(ctx, s.ProbeVideoFPS, path, in, defaults, probeFPS)
}

// DescribeHLSSegmentPlan summarizes the encode path for logging.
func (s *Service) DescribeHLSSegmentPlan(params HLSSegmentParams) string {
	s.mu.RLock()
	resolver := s.resolver
	s.mu.RUnlock()
	return ops.DescribeHLSSegmentPlan(resolver, params)
}

// HLSSegment generates a self-contained MPEG-TS segment for full re-encode on-demand HLS.
//
// Deprecated: for on-demand fMP4 file playback prefer StartHLSVODSegmentJob (see docs/hls-vod-contract.md).
func (s *Service) HLSSegment(ctx context.Context, opts HLSSegmentOptions) ([]byte, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return nil, err
	}
	if err := s.require("HLSSegment"); err != nil {
		return nil, err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return nil, err
	}
	if err := s.ValidateVideoProfile(opts.Profile); err != nil {
		return nil, err
	}
	if err := s.ValidateVideoDecodeProfile(opts.Decode); err != nil {
		return nil, err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	var data []byte
	err := s.runWithClass(ctx, hlsSlotClass(opts), opts.Input.URL, func() error {
		var segErr error
		data, segErr = ops.HLSSegment(ctx, s.runner, caps, opts)
		return wrapOp("HLSSegment", ErrEncodeFailed, segErr)
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// HLSInitAndSegment generates init and media bytes for the first HLS segment.
//
// Deprecated: for on-demand fMP4 file playback prefer StartHLSVODSegmentJob (see docs/hls-vod-contract.md).
func (s *Service) HLSInitAndSegment(ctx context.Context, opts HLSSegmentOptions) (init, media []byte, err error) {
	if err := s.ensureDetected(ctx); err != nil {
		return nil, nil, err
	}
	if err := s.require("HLSSegment"); err != nil {
		return nil, nil, err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return nil, nil, err
	}
	if !opts.Remux && !opts.VideoCopy {
		if err := s.ValidateVideoProfile(opts.Profile); err != nil {
			return nil, nil, err
		}
		if err := s.ValidateVideoDecodeProfile(opts.Decode); err != nil {
			return nil, nil, err
		}
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	err = s.runWithClass(ctx, hlsSlotClass(opts), opts.Input.URL, func() error {
		var segErr error
		init, media, segErr = ops.HLSInitAndSegment(ctx, s.runner, caps, opts)
		return wrapOp("HLSSegment", ErrEncodeFailed, segErr)
	})
	if err != nil {
		return nil, nil, err
	}
	return init, media, nil
}

// HLSSegmentMedia writes a media-only fMP4 fragment for an HLS segment request.
//
// Deprecated: for on-demand fMP4 file playback prefer StartHLSVODSegmentJob (see docs/hls-vod-contract.md).
func (s *Service) HLSSegmentMedia(ctx context.Context, w io.Writer, opts HLSSegmentOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("HLSSegment"); err != nil {
		return err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return err
	}
	if !opts.Remux && !opts.VideoCopy {
		if err := s.ValidateVideoProfile(opts.Profile); err != nil {
			return err
		}
		if err := s.ValidateVideoDecodeProfile(opts.Decode); err != nil {
			return err
		}
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	return s.runWithClass(ctx, hlsSlotClass(opts), opts.Input.URL, func() error {
		return wrapOp("HLSSegment", ErrEncodeFailed, ops.HLSSegmentMedia(ctx, s.runner, caps, w, opts))
	})
}

// BuildHLSVODFFmpegArgs builds frozen argv for a VOD segment encode job (Model A).
func (s *Service) BuildHLSVODFFmpegArgs(opts HLSVODJobOptions) ([]string, error) {
	if err := s.require("HLSVOD"); err != nil {
		return nil, err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return nil, err
	}
	s.mu.RLock()
	caps := s.caps
	runner := s.runner
	s.mu.RUnlock()
	return ops.BuildHLSVODFFmpegArgs(runner, caps, opts)
}

// StartHLSVODSegmentJob launches ffmpeg -f hls writing numbered fMP4 segments for on-demand VOD.
func (s *Service) StartHLSVODSegmentJob(ctx context.Context, opts HLSVODJobOptions) (*HLSVODSegmentJob, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return nil, err
	}
	if err := s.require("HLSVOD"); err != nil {
		return nil, err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return nil, err
	}
	if !opts.Remux && !opts.VideoCopy {
		if err := s.ValidateVideoProfile(opts.Profile); err != nil {
			return nil, err
		}
		if err := s.ValidateVideoDecodeProfile(opts.Decode); err != nil {
			return nil, err
		}
	}
	slot := hlsContinuousSlotClass(ops.HLSContinuousOptions{
		Input:     opts.Input,
		Remux:     opts.Remux,
		VideoCopy: opts.VideoCopy,
		Profile:   opts.Profile,
		Decode:    opts.Decode,
	})
	lease, err := s.acquireLease(ctx, slot, opts.Input.URL)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	job, err := ops.StartHLSVODSegmentJob(ctx, s.runner, caps, opts)
	if err != nil {
		lease.Release()
		return nil, wrapOp("HLSVOD", ErrEncodeFailed, err)
	}
	go func() {
		_ = job.Wait()
		lease.Release()
	}()
	return job, nil
}

// StartHLSContinuous launches ffmpeg -f hls writing fMP4 segments to disk.
//
// Deprecated: for on-demand file playback prefer StartHLSVODSegmentJob and a synthetic VOD playlist (see docs/hls-vod-contract.md).
func (s *Service) StartHLSContinuous(ctx context.Context, opts HLSContinuousOptions) (*HLSContinuousJob, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return nil, err
	}
	if err := s.require("HLSContinuous"); err != nil {
		return nil, err
	}
	if err := s.validateInputHeaders(opts.Input); err != nil {
		return nil, err
	}
	if !opts.Remux && !opts.VideoCopy {
		if err := s.ValidateVideoProfile(opts.Profile); err != nil {
			return nil, err
		}
		if err := s.ValidateVideoDecodeProfile(opts.Decode); err != nil {
			return nil, err
		}
	}
	slot := hlsContinuousSlotClass(opts)
	lease, err := s.acquireLease(ctx, slot, opts.Input.URL)
	if err != nil {
		return nil, err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	job, err := ops.StartHLSContinuous(ctx, s.runner, caps, opts)
	if err != nil {
		lease.Release()
		return nil, wrapOp("HLSContinuous", ErrEncodeFailed, err)
	}
	go func() {
		_ = job.Wait()
		lease.Release()
	}()
	return job, nil
}

// ProbeVideoFPS returns the average frame rate of the first video stream.
func (s *Service) ProbeVideoFPS(ctx context.Context, path string) (float64, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return 0, err
	}
	if err := s.require("ProbeStream"); err != nil {
		return 0, err
	}
	var fps float64
	err := s.runWithClass(ctx, concurrency.SlotProbe, path, func() error {
		var probeErr error
		fps, probeErr = ops.ProbeVideoFPS(ctx, s.runner, path)
		return probeErr
	})
	return fps, err
}

// ProbeVideoKeyframeTimesBounded returns the keyframe times found in the first
// windowSec of the file. See ops.ProbeVideoKeyframeTimesBounded: a bounded
// result can prove stream copy impossible but never that it is safe.
func (s *Service) ProbeVideoKeyframeTimesBounded(ctx context.Context, path string, windowSec float64) ([]float64, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return nil, err
	}
	if err := s.require("ProbeStream"); err != nil {
		return nil, err
	}
	var times []float64
	err := s.runWithClass(ctx, concurrency.SlotProbe, path, func() error {
		var probeErr error
		times, probeErr = ops.ProbeVideoKeyframeTimesBounded(ctx, s.runner, path, windowSec)
		return probeErr
	})
	return times, err
}

// ProbeVideoKeyframeTimes returns keyframe presentation times in seconds.
func (s *Service) ProbeVideoKeyframeTimes(ctx context.Context, path string) ([]float64, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return nil, err
	}
	if err := s.require("ProbeStream"); err != nil {
		return nil, err
	}
	var times []float64
	err := s.runWithClass(ctx, concurrency.SlotProbe, path, func() error {
		var probeErr error
		times, probeErr = ops.ProbeVideoKeyframeTimes(ctx, s.runner, path)
		return probeErr
	})
	return times, err
}

// TimelapseCompileOptions configures timelapse compilation.
type TimelapseCompileOptions = ops.TimelapseCompileOptions

// TimelapseCompile builds a video from snapshot images.
func (s *Service) TimelapseCompile(ctx context.Context, opts TimelapseCompileOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("TimelapseCompile"); err != nil {
		return err
	}
	if err := s.ValidateVideoProfile(opts.Profile); err != nil {
		return err
	}
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	return s.runWithClass(ctx, concurrency.SlotEncode, "", func() error {
		return wrapOp("TimelapseCompile", ErrEncodeFailed, ops.TimelapseCompile(ctx, s.runner, caps, opts))
	})
}

// SubtitleTrack describes an embedded subtitle.
type SubtitleTrack = probe.SubtitleTrack

// DetectSubtitles lists embedded subtitle tracks.
func (s *Service) DetectSubtitles(ctx context.Context, path string) ([]SubtitleTrack, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return nil, err
	}
	if err := s.require("DetectSubtitles"); err != nil {
		return nil, err
	}
	var tracks []SubtitleTrack
	err := s.runWithClass(ctx, concurrency.SlotProbe, path, func() error {
		var probeErr error
		tracks, probeErr = probe.DetectEmbeddedSubtitles(ctx, s.runner, path)
		return probeErr
	})
	return tracks, err
}

// ExtractSubtitle extracts a subtitle stream as WebVTT.
func (s *Service) ExtractSubtitle(ctx context.Context, path string, streamIndex int) (string, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return "", err
	}
	if err := s.require("ExtractSubtitle"); err != nil {
		return "", err
	}
	var out string
	err := s.runWithClass(ctx, concurrency.SlotDecode, path, func() error {
		var probeErr error
		out, probeErr = probe.ExtractSubtitle(ctx, s.runner, path, streamIndex)
		return probeErr
	})
	return out, err
}

// SubtitleWindowOptions is re-exported from probe.
type SubtitleWindowOptions = probe.SubtitleWindowOptions

// ExtractSubtitleWindow extracts WebVTT cues starting in the given absolute
// source timestamp interval, with output timestamps relative to start.
// Demuxer reads use a one-second interleave margin by default.
func (s *Service) ExtractSubtitleWindow(ctx context.Context, path string, streamIndex int, start, duration float64) (string, error) {
	return s.ExtractSubtitleWindowWithOptions(ctx, path, streamIndex, start, duration, SubtitleWindowOptions{})
}

// ExtractSubtitleWindowWithOptions allows callers to override the
// interleave margin without changing the requested output interval.
func (s *Service) ExtractSubtitleWindowWithOptions(ctx context.Context, path string, streamIndex int, start, duration float64, opts SubtitleWindowOptions) (string, error) {
	if err := s.ensureDetected(ctx); err != nil {
		return "", err
	}
	if err := s.require("ExtractSubtitle"); err != nil {
		return "", err
	}
	var out string
	err := s.runWithClass(ctx, concurrency.SlotDecode, path, func() error {
		var extractErr error
		out, extractErr = probe.ExtractSubtitleWindowWithOptions(ctx, s.runner, path, streamIndex, start, duration, opts)
		return extractErr
	})
	return out, err
}

// ConvertHEICOptions configures HEIC conversion.
type ConvertHEICOptions = ops.ConvertHEICOptions

// ConvertHEIC converts HEIC/HEIF images to JPEG.
func (s *Service) ConvertHEIC(ctx context.Context, opts ConvertHEICOptions) error {
	if err := s.ensureDetected(ctx); err != nil {
		return err
	}
	if err := s.require("ConvertHEIC"); err != nil {
		return err
	}
	return s.runWithClass(ctx, concurrency.SlotDecode, opts.InputPath, func() error {
		return wrapOp("ConvertHEIC", ErrEncodeFailed, ops.ConvertHEIC(ctx, s.runner, opts))
	})
}

// VideoDecoderArgs returns resolved input-side decode arguments for a profile.
func (s *Service) VideoDecoderArgs(profile VideoDecodeProfile) ([]string, error) {
	s.mu.RLock()
	resolver := s.resolver
	s.mu.RUnlock()
	if resolver == nil {
		return nil, ErrNotDetected
	}
	return resolver.VideoDecoderArgs(profile)
}

// VideoEncoderArgs returns resolved encoder arguments for a profile.
func (s *Service) VideoEncoderArgs(profile VideoProfile) ([]string, error) {
	s.mu.RLock()
	resolver := s.resolver
	s.mu.RUnlock()
	if resolver == nil {
		return nil, ErrNotDetected
	}
	return resolver.VideoEncoderArgs(profile)
}

// ValidateVideoProfile checks whether a profile is supported before running an operation.
func (s *Service) ValidateVideoProfile(profile VideoProfile) error {
	s.mu.RLock()
	resolver := s.resolver
	s.mu.RUnlock()
	if resolver == nil {
		return ErrNotDetected
	}
	return resolver.ValidateVideoProfile(profile)
}

// ResolveVideoEncoder returns the encoder selection for a profile without building ffmpeg args.
func (s *Service) ResolveVideoEncoder(profile VideoProfile) (capabilities.EncoderSelection, error) {
	s.mu.RLock()
	resolver := s.resolver
	s.mu.RUnlock()
	if resolver == nil {
		return capabilities.EncoderSelection{}, ErrNotDetected
	}
	sel, err := resolver.ResolveEncoder(profile)
	if err != nil {
		return capabilities.EncoderSelection{}, err
	}
	return sel, nil
}

// ValidateVideoDecodeProfile checks whether a decode profile is supported.
func (s *Service) ValidateVideoDecodeProfile(profile VideoDecodeProfile) error {
	s.mu.RLock()
	resolver := s.resolver
	s.mu.RUnlock()
	if resolver == nil {
		return ErrNotDetected
	}
	return resolver.ValidateVideoDecodeProfile(profile)
}

// ResolveVideoDecoder returns the decoder selection for a profile.
func (s *Service) ResolveVideoDecoder(profile VideoDecodeProfile) (capabilities.DecoderSelection, error) {
	s.mu.RLock()
	resolver := s.resolver
	s.mu.RUnlock()
	if resolver == nil {
		return capabilities.DecoderSelection{}, ErrNotDetected
	}
	return resolver.ResolveDecoder(profile)
}

// EncodeOptions returns cached encode paths from startup detection.
func (s *Service) EncodeOptions() []capabilities.EncodeOption {
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	if caps == nil {
		return nil
	}
	return append([]capabilities.EncodeOption(nil), caps.EncodeOptions...)
}

// AvailableEncodeOptions returns encode paths that passed detection.
func (s *Service) AvailableEncodeOptions() []capabilities.EncodeOption {
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	if caps == nil {
		return nil
	}
	return caps.AvailableEncodeOptions()
}

// DecodeOptions returns cached decode paths from startup detection.
func (s *Service) DecodeOptions() []capabilities.DecodeOption {
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	if caps == nil {
		return nil
	}
	return append([]capabilities.DecodeOption(nil), caps.DecodeOptions...)
}

// AvailableDecodeOptions returns decode paths that passed detection.
func (s *Service) AvailableDecodeOptions() []capabilities.DecodeOption {
	s.mu.RLock()
	caps := s.caps
	s.mu.RUnlock()
	if caps == nil {
		return nil
	}
	return caps.AvailableDecodeOptions()
}

func checkMinVersion(caps *capabilities.Capabilities, min capabilities.Version) error {
	ver := caps.FeatureFlags.Version
	if ver == (capabilities.Version{}) {
		parsed, err := capabilities.ParseSemver(caps.FFmpegVersion)
		if err != nil {
			return &VersionTooOldError{Version: caps.FFmpegVersion, Minimum: min.String()}
		}
		ver = parsed
	}
	if capabilities.Compare(ver, min) < 0 {
		return &VersionTooOldError{Version: ver.String(), Minimum: min.String()}
	}
	return nil
}

// DefaultDetectTimeout is the default capability detection timeout.
const DefaultDetectTimeout = 60 * time.Second
