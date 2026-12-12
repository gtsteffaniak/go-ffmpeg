package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"

	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
)

// StreamType identifies input stream protocols.
type StreamType string

const (
	StreamFile StreamType = "file"
	StreamRTSP StreamType = "rtsp"
	StreamHLS  StreamType = "hls"
	StreamHTTP StreamType = "http"
)

// ProbeStreamOptions configures stream probing.
type ProbeStreamOptions struct {
	IncludeVideoCodecString bool // Read v:0 decoder configuration for local browser playback.
	URL                     string
	StreamType              StreamType
	Timeout                 time.Duration
}

// StreamInfo holds ffprobe results for a stream.
type StreamInfo struct {
	VideoCodecString string `json:"videoCodecString,omitempty"`
	IsValid          bool   `json:"isValid"`
	HasVideo         bool   `json:"hasVideo"`
	HasAudio         bool   `json:"hasAudio"`
	VideoCodec       string `json:"videoCodec,omitempty"`
	AudioCodec       string `json:"audioCodec,omitempty"`
	VideoProfile     string `json:"videoProfile,omitempty"`
	VideoLevel       int    `json:"videoLevel,omitempty"`
	VideoTag         string `json:"videoTag,omitempty"`
	ColorTransfer    string `json:"colorTransfer,omitempty"`
	ColorPrimaries   string `json:"colorPrimaries,omitempty"`
	AudioProfile     string `json:"audioProfile,omitempty"`
	AudioBitrate     int    `json:"audioBitrate,omitempty"`
	Channels         int    `json:"channels,omitempty"`
	SampleRate       int    `json:"sampleRate,omitempty"`
	VideoBitrate     int    `json:"videoBitrate,omitempty"`
	Width            int    `json:"width,omitempty"`
	Height           int    `json:"height,omitempty"`
	// PixelFormat is the first video stream's pix_fmt (e.g. yuv420p, yuv420p10le).
	PixelFormat string `json:"pixelFormat,omitempty"`
	// FrameRate is r_frame_rate and TimeBase is the stream time_base, both as ffprobe prints them.
	FrameRate string  `json:"frameRate,omitempty"`
	TimeBase  string  `json:"timeBase,omitempty"`
	Duration  float64 `json:"duration,omitempty"`
	// StartTime is the container timeline offset of the first packet (format start_time).
	StartTime  float64 `json:"startTime,omitempty"`
	FormatName string  `json:"formatName,omitempty"`
	Message    string  `json:"message,omitempty"`
}

// ProbeStream runs ffprobe against a URL or file.
func ProbeStream(ctx context.Context, runner *ffexec.Runner, opts ProbeStreamOptions) (StreamInfo, error) {
	info := StreamInfo{Message: "probe failed or stream invalid"}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args := []string{
		"-v", "info",
		"-print_format", "json",
		"-show_streams",
		"-show_format",
	}
	args = runner.AppendProtocolWhitelistArgs(args)
	switch strings.ToLower(string(opts.StreamType)) {
	case "rtsp":
		args = append(args,
			"-rtsp_transport", "tcp",
			"-analyzeduration", "10000000",
			"-probesize", "50000000",
			"-timeout", "10000000",
		)
	case "hls", "http", "https":
		args = append(args, "-rw_timeout", "5000000")
	}
	args = append(args, opts.URL)

	res, err := runner.RunFFprobe(pctx, args...)
	if pctx.Err() == context.DeadlineExceeded {
		info.Message = "probe timeout"
		return info, fmt.Errorf("probe timeout: %w", err)
	}
	if err != nil {
		info.Message = res.Stderr
		if info.Message == "" {
			info.Message = err.Error()
		}
		return info, err
	}

	var result struct {
		Streams []probeStreamEntry `json:"streams"`
		Format  struct {
			FormatName string `json:"format_name"`
			BitRate    string `json:"bit_rate"`
			Duration   string `json:"duration"`
			StartTime  string `json:"start_time"`
		} `json:"format"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &result); err != nil {
		info.Message = err.Error()
		return info, err
	}
	if len(result.Streams) == 0 {
		info.Message = "no streams found"
		return info, fmt.Errorf("no streams found")
	}

	info.IsValid = true
	info.FormatName = result.Format.FormatName
	if d, err := strconv.ParseFloat(result.Format.Duration, 64); err == nil {
		info.Duration = d
	}
	if st, err := strconv.ParseFloat(result.Format.StartTime, 64); err == nil && st > 0 {
		info.StartTime = st
	}

	hasVideoBitrate := applyProbeStreams(&info, result.Streams)
	if opts.IncludeVideoCodecString && opts.StreamType == StreamFile && info.HasVideo {
		info.VideoCodecString = probeVideoCodec(pctx, runner, opts.URL, info.VideoCodec)
	}
	if info.HasVideo && !hasVideoBitrate && result.Format.BitRate != "" {
		if br, err := strconv.Atoi(result.Format.BitRate); err == nil {
			info.VideoBitrate = br
		}
	}
	if info.IsValid {
		info.Message = ""
	}
	return info, nil
}

type probeStreamEntry struct {
	Profile        string `json:"profile"`
	Level          int    `json:"level"`
	CodecTag       string `json:"codec_tag_string"`
	ColorTransfer  string `json:"color_transfer"`
	ColorPrimaries string `json:"color_primaries"`
	Channels       int    `json:"channels"`
	SampleRate     string `json:"sample_rate"`
	CodecType      string `json:"codec_type"`
	CodecName      string `json:"codec_name"`
	BitRate        string `json:"bit_rate"`
	AvgFrameRate   string `json:"avg_frame_rate"`
	RFrameRate     string `json:"r_frame_rate"`
	TimeBase       string `json:"time_base"`
	PixFmt         string `json:"pix_fmt"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
}

// applyProbeStreams records the first video and first audio stream, matching ffmpeg -map 0:v:0 / 0:a:0.
func applyProbeStreams(info *StreamInfo, streams []probeStreamEntry) (hasVideoBitrate bool) {
	for _, s := range streams {
		switch s.CodecType {
		case "video":
			if info.HasVideo {
				continue
			}
			info.HasVideo = true
			info.VideoCodec = s.CodecName
			info.VideoProfile = s.Profile
			info.VideoLevel = s.Level
			info.VideoTag = s.CodecTag
			info.ColorTransfer = s.ColorTransfer
			info.ColorPrimaries = s.ColorPrimaries
			info.Width = s.Width
			info.Height = s.Height
			info.PixelFormat = s.PixFmt
			info.FrameRate = s.RFrameRate
			info.TimeBase = s.TimeBase
			if s.BitRate != "" {
				if br, err := strconv.Atoi(s.BitRate); err == nil && br > 0 {
					info.VideoBitrate = br
					hasVideoBitrate = true
				}
			}
		case "audio":
			if info.HasAudio {
				continue
			}
			info.HasAudio = true
			info.AudioCodec = s.CodecName
			info.AudioProfile = s.Profile
			info.Channels = s.Channels
			info.SampleRate, _ = strconv.Atoi(s.SampleRate)
			info.AudioBitrate, _ = strconv.Atoi(s.BitRate)
		}
	}
	return hasVideoBitrate
}

// GetMediaDuration returns media duration in seconds.
func GetMediaDuration(ctx context.Context, runner *ffexec.Runner, path string) (float64, error) {
	args := runner.AppendProtocolWhitelistArgs([]string{
		"-v", "error",
		"-show_entries", "format=duration",
		"-of", "default=noprint_wrappers=1:nokey=1",
	})
	args = append(args, path)
	res, err := runner.RunFFprobe(ctx, args...)
	if err != nil {
		return 0, err
	}
	durStr := strings.TrimSpace(res.Stdout)
	if durStr == "" || durStr == "N/A" {
		return 0, fmt.Errorf("duration unavailable")
	}
	dur, err := strconv.ParseFloat(durStr, 64)
	if err != nil || dur <= 0 {
		return 0, fmt.Errorf("invalid duration: %s", durStr)
	}
	return dur, nil
}

// GetImageDimensions returns width and height of the first video stream.
func GetImageDimensions(ctx context.Context, runner *ffexec.Runner, path string) (width, height int, err error) {
	args := runner.AppendProtocolWhitelistArgs([]string{
		"-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height",
		"-of", "csv=p=0",
	})
	args = append(args, path)
	res, err := runner.RunFFprobe(ctx, args...)
	if err != nil {
		return 0, 0, err
	}
	parts := strings.Split(strings.TrimSpace(res.Stdout), ",")
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("unexpected ffprobe output: %s", res.Stdout)
	}
	width, err = strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, err
	}
	height, err = strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, err
	}
	return width, height, nil
}

// SubtitleTrack describes an embedded subtitle stream.
type SubtitleTrack struct {
	Index    int    `json:"index"`
	Codec    string `json:"codec"`
	Language string `json:"language,omitempty"`
	Title    string `json:"title,omitempty"`
}

// DetectEmbeddedSubtitles lists embedded subtitle streams.
func DetectEmbeddedSubtitles(ctx context.Context, runner *ffexec.Runner, path string) ([]SubtitleTrack, error) {
	args := runner.AppendProtocolWhitelistArgs([]string{
		"-v", "quiet",
		"-print_format", "json",
		"-show_streams",
	})
	args = append(args, path)
	res, err := runner.RunFFprobe(ctx, args...)
	if err != nil {
		return nil, err
	}
	var output struct {
		Streams []struct {
			Index     int               `json:"index"`
			CodecType string            `json:"codec_type"`
			CodecName string            `json:"codec_name"`
			Tags      map[string]string `json:"tags"`
		} `json:"streams"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &output); err != nil {
		return nil, err
	}
	var tracks []SubtitleTrack
	for _, s := range output.Streams {
		if s.CodecType != "subtitle" {
			continue
		}
		t := SubtitleTrack{Index: s.Index, Codec: s.CodecName}
		if s.Tags != nil {
			t.Language = s.Tags["language"]
			t.Title = s.Tags["title"]
		}
		tracks = append(tracks, t)
	}
	return tracks, nil
}

// ExtractSubtitle extracts a subtitle stream to WebVTT text.
func ExtractSubtitle(ctx context.Context, runner *ffexec.Runner, path string, streamIndex int) (string, error) {
	return extractSubtitle(ctx, runner, path, streamIndex, 0)
}

const defaultSubtitleInterleaveMarginSec = 1.0

// SubtitleWindowOptions controls the bounded subtitle extraction read margin.
type SubtitleWindowOptions struct {
	// InterleaveMarginSec extends the demuxer outpoint, not the output
	// interval. Zero uses the default of one second. A positive finite
	// value overrides it; negative or non-finite values are invalid.
	InterleaveMarginSec float64
}

// ExtractSubtitleWindow extracts cues starting in [start, start+duration),
// where start is an absolute source timestamp in seconds (including any
// container start_time). Output timestamps are relative to start; cue end
// times are preserved. A one-second interleave margin extends the demuxer
// outpoint, avoiding unbounded scans for the next sparse subtitle packet.
// Packets delayed beyond the margin may still be missed. Seek preroll,
// probing and container layout can also affect the actual bytes read.
func ExtractSubtitleWindow(ctx context.Context, runner *ffexec.Runner, path string, streamIndex int, start, duration float64) (string, error) {
	return ExtractSubtitleWindowWithOptions(ctx, runner, path, streamIndex, start, duration, SubtitleWindowOptions{})
}

// ExtractSubtitleWindowWithOptions extracts the same interval with a
// configurable interleave margin. The output interval is unchanged.
func ExtractSubtitleWindowWithOptions(ctx context.Context, runner *ffexec.Runner, path string, streamIndex int, start, duration float64, opts SubtitleWindowOptions) (string, error) {
	if streamIndex < 0 || math.IsNaN(start) || math.IsInf(start, 0) ||
		math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 || math.IsInf(start+duration, 0) {
		return "", fmt.Errorf("invalid subtitle interval")
	}
	margin := opts.InterleaveMarginSec
	if math.IsNaN(margin) || math.IsInf(margin, 0) || margin < 0 {
		return "", fmt.Errorf("invalid subtitle interleave margin")
	}
	if margin == 0 {
		margin = defaultSubtitleInterleaveMarginSec
	}
	readDuration := duration + margin
	if math.IsInf(readDuration, 0) || math.IsInf(start+readDuration, 0) {
		return "", fmt.Errorf("invalid subtitle read interval")
	}
	manifest, err := ffexec.WriteConcatWindow(path, start, readDuration)
	if err != nil {
		return "", err
	}
	defer os.Remove(manifest)
	return extractSubtitle(ctx, runner, manifest, streamIndex, duration)
}

func extractSubtitle(ctx context.Context, runner *ffexec.Runner, path string, streamIndex int, duration float64) (string, error) {
	args := runner.AppendProtocolWhitelistArgs([]string{"-hide_banner", "-nostats"})
	if duration > 0 {
		// The concat demuxer makes times relative to the inpoint. Keep
		// that clock even when it reads an earlier keyframe for preroll.
		args = append(args, "-copyts", "-f", "concat", "-safe", "0")
	}
	args = append(args, "-i", path)
	if duration > 0 {
		// The manifest extends the read interval to tolerate interleaving
		// delays. Limit the output to the original window and preserve
		// complete cue durations.
		args = append(args, "-ss", "0", "-t", strconv.FormatFloat(duration, 'f', 6, 64), "-avoid_negative_ts", "disabled")
	}
	args = append(args,
		"-map", fmt.Sprintf("0:%d", streamIndex),
		"-c:s", "webvtt",
		"-f", "webvtt",
		"-",
	)
	res, err := runner.RunFFmpeg(ctx, args...)
	if err != nil {
		return "", err
	}
	return res.Stdout, nil
}
