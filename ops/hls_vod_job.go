package ops

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	"github.com/gtsteffaniak/go-ffmpeg/encode"
	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
)

// VODSubtitleOutput is a separate WebVTT output from the same input demuxer.
type VODSubtitleOutput struct {
	StreamIndex int
	Path        string
}

// HLSVODJobOptions configures a forward-encoding ffmpeg -f hls job for on-demand VOD (Model A).
// StartIndex and StartSec describe where this job continues on the synthetic playlist timeline.
type HLSVODJobOptions struct {
	Input      InputSource
	OutputDir  string
	StartIndex int
	// StartSec is the playlist-local media time of segment StartIndex (starts[i] from VODSegmentList).
	StartSec float64
	// SegmentSec is the transcode grid length (-hls_time and forced keyframe interval).
	SegmentSec float64
	// InputStartTimeSec is the container start_time from ffprobe (added for ffmpeg input -ss).
	InputStartTimeSec float64
	// KeyframeSeekTimes, when set, snap input -ss for remux/video-copy jobs.
	KeyframeSeekTimes []float64
	Decode            encode.VideoDecodeProfile
	Profile           encode.VideoProfile
	MaxHeight         int
	Remux             bool
	VideoCopy         bool
	GOP               int
	InputVideoCodec   string
	OmitAudio         bool
	// Throttle paces input reading (-readrate) for transcode jobs. Ignored for
	// remux/video-copy pipelines, which are I/O-bound rather than CPU-bound.
	// Version-gated flags are emitted only when the ffmpeg build supports them.
	Throttle encode.ThrottleConfig
	// ClearSegmentsFromIndex removes stale segment output at indices >= StartIndex
	// before starting, stopping at the first already-ready segment — which also
	// bounds the job (see StopIndex) so a repositioned run fills the gap and
	// hands off to the cached tail instead of deleting and re-encoding over it.
	ClearSegmentsFromIndex bool
	// StopIndex, when greater than StartIndex, ends the job just before that
	// segment via an output -t bound. ClearSegmentsFromIndex sets it to the
	// first ready segment it finds at or after StartIndex.
	StopIndex int
	// SegmentList enables explicit-cut copy/remux jobs aligned to the synthetic playlist grid.
	SegmentList *VODSegmentList
	// Session, when set, registers the job and tracks partial segment output for kill cleanup.
	Session               *HLSVODSession
	SubtitleOutputs       []VODSubtitleOutput
	subtitleInputManifest string
}

// VideoOnly reports whether audio is omitted.
func (o HLSVODJobOptions) VideoOnly() bool {
	return o.OmitAudio
}

// VideoCopyPipeline reports remux or video-copy (non-transcode) HLS VOD jobs.
func (o HLSVODJobOptions) VideoCopyPipeline() bool {
	return o.Remux || o.VideoCopy
}

// HLSVODSegmentJob runs ffmpeg until EOF, cancellation, or error. Segments are published atomically
// via ffmpeg's temp_file HLS flag directly under seg/.
type HLSVODSegmentJob struct {
	ffmpegDone chan struct{}
	stop       context.CancelFunc
	stderrMon  *vtDecodeStderrMonitor
	startSec   float64
	startIndex int
	stopIndex  int
	mu         sync.Mutex
	err        error
}

// StartSec returns the playlist timeline anchor for this job (segment StartIndex start time).
func (j *HLSVODSegmentJob) StartSec() float64 {
	if j == nil {
		return 0
	}
	return j.startSec
}

// StartIndex returns the first segment number this job emits.
func (j *HLSVODSegmentJob) StartIndex() int {
	if j == nil {
		return 0
	}
	return j.startIndex
}

// StopIndex returns the exclusive segment bound for bounded jobs (0 when unbounded).
func (j *HLSVODSegmentJob) StopIndex() int {
	if j == nil {
		return 0
	}
	return j.stopIndex
}

// Running reports whether ffmpeg is still active (non-blocking).
func (j *HLSVODSegmentJob) Running() bool {
	if j == nil || j.ffmpegDone == nil {
		return false
	}
	select {
	case <-j.ffmpegDone:
		return false
	default:
		return true
	}
}

// Cancel stops ffmpeg.
func (j *HLSVODSegmentJob) Cancel() {
	if j == nil || j.stop == nil {
		return
	}
	j.stop()
}

// Wait blocks until ffmpeg exits.
func (j *HLSVODSegmentJob) Wait() error {
	if j == nil {
		return nil
	}
	if j.ffmpegDone != nil {
		<-j.ffmpegDone
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.err
}

// Done returns a channel that receives when ffmpeg exits.
func (j *HLSVODSegmentJob) Done() <-chan error {
	if j == nil {
		ch := make(chan error, 1)
		ch <- nil
		close(ch)
		return ch
	}
	ch := make(chan error, 1)
	go func() {
		if j.ffmpegDone != nil {
			<-j.ffmpegDone
		}
		j.mu.Lock()
		err := j.err
		j.mu.Unlock()
		ch <- err
		close(ch)
	}()
	return ch
}

// VTDecodeUnreliable reports sustained VideoToolbox hardware decode failures in stderr.
func (j *HLSVODSegmentJob) VTDecodeUnreliable() bool {
	if j == nil {
		return false
	}
	return j.stderrMon.VTDecodeUnreliable()
}

// SoftwareDecodeUnreliable reports sustained software decoder corruption in stderr.
func (j *HLSVODSegmentJob) SoftwareDecodeUnreliable() bool {
	if j == nil {
		return false
	}
	return j.stderrMon.SoftwareDecodeUnreliable()
}

func prepareVODOutputLayout(outDir string, opts *HLSVODJobOptions) error {
	segDir := filepath.Join(outDir, HLSVODSegmentSubdir)
	if opts.ClearSegmentsFromIndex {
		bound, err := clearStaleVODSegments(outDir, *opts)
		if err != nil {
			return err
		}
		if bound > opts.StartIndex && (opts.StopIndex <= opts.StartIndex || bound < opts.StopIndex) {
			opts.StopIndex = bound
		}
	}
	return os.MkdirAll(segDir, 0o755)
}

// clearStaleVODSegments removes stale output at or after a rewrite's
// StartIndex: leftover *.m4s.tmp partials (never publishable once the writing
// job is gone) and any not-ready segment, stopping at the first already-ready
// segment. That index is the hand-off bound a repositioned job should stop at
// instead of re-encoding over it. Returns 0 when nothing ready follows.
func clearStaleVODSegments(outDir string, opts HLSVODJobOptions) (int, error) {
	segDir := filepath.Join(outDir, HLSVODSegmentSubdir)
	entries, err := os.ReadDir(segDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	explicitCopy := vodCopyUsesExplicitSegmentCuts(opts)
	bound := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		tmp := strings.HasSuffix(name, hlsVODSegmentTmpSuffix)
		base := strings.TrimSuffix(name, hlsVODSegmentTmpSuffix)
		if !strings.HasSuffix(base, ".m4s") {
			continue
		}
		var idx int
		if _, err := fmt.Sscanf(base, "%05d.m4s", &idx); err != nil {
			continue
		}
		path := filepath.Join(segDir, name)
		if tmp {
			_ = os.Remove(path)
			continue
		}
		if idx < opts.StartIndex || bound > 0 {
			continue
		}
		if opts.StopIndex > opts.StartIndex && idx >= opts.StopIndex {
			continue
		}
		ready, err := vodSegmentReadyForRewrite(outDir, idx, explicitCopy)
		if err != nil {
			return 0, err
		}
		if ready {
			bound = idx
			continue
		}
		_ = os.Remove(path)
		_ = os.Remove(path + hlsVODSegmentTmpSuffix)
	}
	return bound, nil
}

// vodSegmentReadyForRewrite reports whether a segment already on disk is
// publishable at rewrite time (no job running). Explicit-cut copy segments
// fall back to fragment checks since the dead job's CSV stopped updating.
func vodSegmentReadyForRewrite(outDir string, index int, explicitCopy bool) (bool, error) {
	if explicitCopy {
		return HLSVODExplicitCopySegmentReady(outDir, index, false)
	}
	return hlsVODSegmentReadyAt(HLSVODSegmentPath(outDir, index))
}

// BuildHLSVODFFmpegArgs builds frozen argv for a Model A forward segment encode job.
// The host must not mutate these flags; see docs/hls-vod-contract.md.
func BuildHLSVODFFmpegArgs(runner *ffexec.Runner, caps *capabilities.Capabilities, opts HLSVODJobOptions) ([]string, error) {
	if opts.SegmentSec <= 0 {
		opts.SegmentSec = DefaultHLSSegmentDurationSec
	}
	segDur := opts.SegmentSec
	gop := opts.GOP
	if gop <= 0 {
		gop = HLSSegmentGOP(defaultHLSSegmentFPS, DefaultOnDemandHLSDefaults())
	}

	args := []string{"-hide_banner", "-nostats", "-loglevel", hlsFFmpegLogLevel(runner), "-y"}
	videoCopyPipeline := opts.Remux || opts.VideoCopy
	explicitCopyCuts := vodCopyUsesExplicitSegmentCuts(opts)
	inputSeek := vodInputSeekMediaSec(opts)
	inputSeek = HLSInputSeekSec(inputSeek, opts.InputStartTimeSec)
	if opts.Remux && inputSeek > hlsStartTimeEpsilonSec {
		inputSeek += vodRemuxInputSeekPadSec
	}
	if opts.subtitleInputManifest == "" && inputSeek > hlsStartTimeEpsilonSec {
		args = append(args, "-ss", fmt.Sprintf("%.3f", inputSeek))
	}
	if videoCopyPipeline {
		args = appendHLSInputTimestampFlags(args)
		if explicitCopyCuts {
			args = appendHLSTranscodeCopyTimestampArgs(args)
			args = append(args, "-start_at_zero")
		}
	}
	var inputExtra *InputExtraFlags
	if !videoCopyPipeline && opts.Throttle.Enabled && caps != nil {
		inputExtra = &InputExtraFlags{Throttle: &opts.Throttle, Features: caps.FeatureFlags}
	}
	args = appendInputFlags(args, runner, opts.Input, nil, inputExtra)
	if !videoCopyPipeline {
		resolver := encode.NewResolver(caps)
		if initArgs := resolver.VideoToolboxPreInputInit(opts.Decode, opts.Profile); len(initArgs) > 0 {
			args = append(args, initArgs...)
		}
		decodeArgs, err := resolver.VideoDecoderArgs(opts.Decode)
		if err != nil {
			return nil, err
		}
		args = append(args, decodeArgs...)
		args = append(args, "-fflags", "+discardcorrupt+genpts")
	}
	stopSec := vodJobStopDurationSec(opts)
	if opts.subtitleInputManifest == "" && videoCopyPipeline && explicitCopyCuts && stopSec > 0 {
		// With -copyts, an output -t uses the preserved media timestamps.
		// Bound the input instead so mid-file jobs read a relative duration.
		args = append(args, "-t", fmt.Sprintf("%.3f", stopSec))
	}
	if opts.subtitleInputManifest != "" {
		if videoCopyPipeline && explicitCopyCuts {
			// The concat demuxer rebases to its inpoint. Restore the original
			// media offset used by the explicit-cut copy pipeline.
			args = append(args, "-itsoffset", fmt.Sprintf("%.6f", inputSeek-opts.InputStartTimeSec))
		}
		args = append(args, "-f", "concat", "-safe", "0", "-i", opts.subtitleInputManifest)
	} else {
		args = append(args, "-i", opts.Input.URL)
	}
	args = append(args, "-map", "0:v:0")
	if !opts.VideoOnly() {
		args = append(args, "-map", "0:a:0?")
	}
	args = append(args, "-sn", "-dn")

	switch {
	case opts.Remux:
		args = append(args, "-c:v", "copy")
		if !opts.VideoOnly() {
			args = append(args, "-c:a", "copy")
		}
	case opts.VideoCopy:
		args = append(args, "-c:v", "copy")
		if !opts.VideoOnly() {
			if explicitCopyCuts && inputSeek > hlsStartTimeEpsilonSec {
				// Input seek can land on an earlier GOP (e.g. Matroska cues
				// indexed by decode timestamps). Copied video must start at
				// the requested keyframe, like the accurately sought audio.
				args = append(args, "-copypriorss", "0")
			}
			audioFilter := vodAudioResampleFilter(opts.StartSec)
			args = append(args,
				"-c:a", "aac",
				"-ar", "48000",
				"-ac", "2",
				"-profile:a", "aac_low",
				"-af", audioFilter,
				"-bsf:a", "aac_adtstoasc",
			)
		}
	default:
		resolver := encode.NewResolver(caps)
		vidArgs, err := resolver.VideoEncoderArgs(opts.Profile)
		if err != nil {
			return nil, err
		}
		filterArgs, err := resolver.VideoFilterArgs(opts.Profile, opts.Decode, opts.MaxHeight)
		if err != nil {
			return nil, err
		}
		args = append(args, filterArgs...)
		args = append(args, vidArgs...)
		encSel, encErr := resolver.ResolveEncoder(opts.Profile)
		if encErr == nil && (opts.Profile.Codec == "" || opts.Profile.Codec == encode.CodecH264) {
			args = encode.AppendH264FMP4CompatArgs(args, encSel.Accel, opts.MaxHeight)
		}
		x264Only := encErr == nil && (encSel.Accel == capabilities.AccelNone || encSel.Accel == "")
		args = append(args, "-video_track_timescale", "90000", "-g", fmt.Sprintf("%d", gop), "-keyint_min", fmt.Sprintf("%d", gop))
		if x264Only {
			args = append(args, "-sc_threshold", "0")
		}
		args = append(args, "-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%.3f)", segDur))
		if !opts.VideoOnly() {
			audioFilter := vodAudioResampleFilter(opts.StartSec)
			args = append(args,
				"-c:a", "aac",
				"-ar", "48000",
				"-ac", "2",
				"-profile:a", "aac_low",
				"-af", audioFilter,
			)
		}
	}

	if videoCopyPipeline {
		if tag := fmp4CopyVideoTag(opts.InputVideoCodec); tag != "" {
			args = append(args, "-tag:v", tag)
		}
	}
	if videoCopyPipeline && explicitCopyCuts {
		args = append(args, "-max_muxing_queue_size", "128")
		args = appendVODCopyExplicitSegmentMuxerArgs(args, opts)
		return appendVODSubtitleOutputs(args, opts, 0), nil
	}
	if videoCopyPipeline {
		args = appendHLSVODOutputTimestampArgs(args, opts.StartSec)
	} else {
		// Playlist-local timestamps: one constant offset per job, no per-segment tfdt surgery for transcode.
		args = appendHLSVODOutputTimestampArgs(args, opts.StartSec)
	}

	if stopSec > 0 {
		args = append(args, "-t", fmt.Sprintf("%.3f", stopSec))
	}
	args = append(args,
		"-max_muxing_queue_size", "128",
		"-f", "hls",
		"-max_delay", "5000000",
		"-hls_time", fmt.Sprintf("%.3f", segDur),
		"-hls_segment_type", "fmp4",
		"-hls_fmp4_init_filename", HLSVODInitFilename,
		"-hls_segment_filename", HLSVODSegmentNamePattern,
		"-start_number", fmt.Sprintf("%d", opts.StartIndex),
		"-hls_list_size", "0",
		"-hls_flags", "temp_file+independent_segments",
	)
	if videoCopyPipeline && (opts.StartIndex > 0 || opts.StartSec > hlsStartTimeEpsilonSec) {
		args = append(args, "-hls_segment_options", "movflags=+frag_discont+skip_sidx")
	}
	args = append(args, HLSVODInternalPlaylistName)
	offset := opts.StartSec
	if videoCopyPipeline && opts.subtitleInputManifest == "" {
		offset = 0 // copy jobs retain media timestamps
	}
	return appendVODSubtitleOutputs(args, opts, offset), nil
}

func appendVODSubtitleOutputs(args []string, opts HLSVODJobOptions, offset float64) []string {
	for _, output := range opts.SubtitleOutputs {
		args = append(args, "-map", fmt.Sprintf("0:%d", output.StreamIndex),
			"-c:s", "webvtt", "-flush_packets", "1",
			"-avoid_negative_ts", "disabled",
			"-output_ts_offset", fmt.Sprintf("%.3f", offset),
			"-f", "webvtt", output.Path)
	}
	return args
}

// vodJobStopDurationSec returns the relative duration bound that stops a
// repositioned job on the StopIndex segment boundary, or 0 when unbounded.
func vodJobStopDurationSec(opts HLSVODJobOptions) float64 {
	if opts.StopIndex <= opts.StartIndex {
		return 0
	}
	bound := opts.StartSec + float64(opts.StopIndex-opts.StartIndex)*opts.SegmentSec
	if opts.SegmentList != nil && opts.StopIndex < opts.SegmentList.Count() {
		bound = opts.SegmentList.Starts[opts.StopIndex]
	}
	base := opts.StartSec
	if opts.VideoCopyPipeline() {
		base = vodCopyKeyframeSeekSec(opts)
		if opts.Remux && HLSInputSeekSec(base, opts.InputStartTimeSec) > hlsStartTimeEpsilonSec {
			base += vodRemuxInputSeekPadSec
		}
	}
	d := bound - base
	if d <= 0 {
		return 0
	}
	return d
}

func vodInputSeekMediaSec(opts HLSVODJobOptions) float64 {
	mediaSeek := opts.StartSec
	if (opts.Remux || opts.VideoCopy) && len(opts.KeyframeSeekTimes) > 0 {
		mediaSeek = KeyframeSeekBefore(opts.KeyframeSeekTimes, opts.StartSec)
	}
	if mediaSeek < 0 {
		mediaSeek = 0
	}
	return mediaSeek
}

// aresample async=1 is enough for A/V drift; avoid huge async windows (e.g. 192000) that pad silence on seeks.
// appendHLSVODOutputTimestampArgs shifts muxed fMP4 tfdt to the synthetic playlist timeline.
func appendHLSVODOutputTimestampArgs(args []string, startSec float64) []string {
	if startSec > hlsStartTimeEpsilonSec {
		args = append(args, "-avoid_negative_ts", "disabled", "-output_ts_offset", fmt.Sprintf("%.6f", startSec))
		return args
	}
	return append(args, "-avoid_negative_ts", "make_zero")
}

// vodAbsLocalInputURL applies filepath.Abs only to local paths (not http/rtsp URLs).
func vodAbsLocalInputURL(url string) string {
	if url == "" || strings.Contains(url, "://") {
		return url
	}
	if abs, err := filepath.Abs(url); err == nil {
		return abs
	}
	return url
}

func vodAudioResampleFilter(startSec float64) string {
	if startSec <= hlsStartTimeEpsilonSec {
		return "aresample=async=1:first_pts=0"
	}
	return "aresample=async=1"
}

// StartHLSVODSegmentJob launches ffmpeg writing fMP4 segments for on-demand VOD Model A.
func StartHLSVODSegmentJob(parent context.Context, runner *ffexec.Runner, caps *capabilities.Capabilities, opts HLSVODJobOptions) (*HLSVODSegmentJob, error) {
	if runner == nil || caps == nil {
		return nil, fmt.Errorf("hls vod: runner or capabilities missing")
	}
	if strings.TrimSpace(opts.OutputDir) == "" {
		return nil, fmt.Errorf("hls vod: output dir required")
	}
	if opts.SegmentSec <= 0 {
		opts.SegmentSec = DefaultHLSSegmentDurationSec
	}
	outDir, err := filepath.Abs(opts.OutputDir)
	if err != nil {
		return nil, fmt.Errorf("hls vod: output dir: %w", err)
	}
	opts.OutputDir = outDir
	inputURL := vodAbsLocalInputURL(opts.Input.URL)
	if inputURL != opts.Input.URL {
		opts.Input = InputSource{URL: inputURL, StreamType: opts.Input.StreamType}
	}
	if err := prepareVODOutputLayout(outDir, &opts); err != nil {
		return nil, err
	}

	if duration := vodJobStopDurationSec(opts); duration > 0 && len(opts.SubtitleOutputs) > 0 {
		seek := HLSInputSeekSec(vodInputSeekMediaSec(opts), opts.InputStartTimeSec)
		if opts.Remux && seek > hlsStartTimeEpsilonSec {
			seek += vodRemuxInputSeekPadSec
		}
		opts.subtitleInputManifest, err = ffexec.WriteConcatWindow(opts.Input.URL, seek, duration)
		if err != nil {
			return nil, err
		}
	}
	args, err := BuildHLSVODFFmpegArgs(runner, caps, opts)
	if err != nil {
		if opts.subtitleInputManifest != "" {
			os.Remove(opts.subtitleInputManifest)
		}
		return nil, err
	}

	ctx, cancel := context.WithCancel(parent)
	cmd := ffexec.CommandContext(ctx, runner.FFmpegPath, args...)
	cmd.Dir = outDir
	stderr := newStderrTail(continuousStderrTailMax)
	var dst io.Writer = stderr
	if runner.VerboseFFmpeg {
		dst = io.MultiWriter(os.Stderr, stderr)
	}
	stderrMon := newVTDecodeStderrMonitor(dst)
	cmd.Stderr = stderrMon

	job := &HLSVODSegmentJob{
		ffmpegDone: make(chan struct{}),
		stop:       cancel,
		stderrMon:  stderrMon,
		startSec:   opts.StartSec,
		startIndex: opts.StartIndex,
		stopIndex:  opts.StopIndex,
	}
	go func() {
		err := cmd.Run()
		if opts.subtitleInputManifest != "" {
			os.Remove(opts.subtitleInputManifest)
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		} else if err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg != "" {
				err = fmt.Errorf("%w: %s", err, msg)
			}
		}
		cancel()
		job.mu.Lock()
		job.err = err
		job.mu.Unlock()
		close(job.ffmpegDone)
	}()
	if opts.Session != nil {
		opts.Session.InstallJob(job, vodCopyUsesExplicitSegmentCuts(opts))
	}
	return job, nil
}
