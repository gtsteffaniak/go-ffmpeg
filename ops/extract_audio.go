package ops

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// AudioCodecMode selects how ExtractAudio produces the output audio stream.
type AudioCodecMode string

const (
	// AudioModeAuto copies when the source codec already matches the target
	// (inferred from OutputPath extension) and no resample is requested,
	// otherwise it re-encodes. This is the zero value.
	AudioModeAuto AudioCodecMode = ""
	// AudioModeCopy always stream-copies the first audio stream.
	AudioModeCopy AudioCodecMode = "copy"
	// AudioModeAAC re-encodes to AAC (native encoder).
	AudioModeAAC AudioCodecMode = "aac"
	// AudioModeMP3 re-encodes to MP3 (libmp3lame).
	AudioModeMP3 AudioCodecMode = "mp3"
	// AudioModeOpus re-encodes to Opus (libopus).
	AudioModeOpus AudioCodecMode = "opus"
	// AudioModeFLAC re-encodes to FLAC (native encoder, lossless).
	AudioModeFLAC AudioCodecMode = "flac"
)

// audioAction values reported in ExtractAudioPlan.Action.
const (
	ExtractAudioActionCopy      = "copy"
	ExtractAudioActionTranscode = "transcode"
)

// ExtractAudioOptions extracts the first audio stream from Input to
// OutputPath as a standalone audio file.
type ExtractAudioOptions struct {
	Input      InputSource
	OutputPath string
	// Mode selects copy vs re-encode. Zero (AudioModeAuto) infers the target
	// codec from OutputPath's extension (.m4a/.aac→aac, .mp3→mp3, .opus/.ogg→opus,
	// .flac→flac, .wav→pcm), copies when the source already matches, and
	// re-encodes otherwise.
	Mode AudioCodecMode
	// BitrateKbps sets -b:a for re-encodes (0 = encoder default / VBR where
	// applicable). Ignored for copy and FLAC.
	BitrateKbps int
	// SampleRate sets -ar for re-encodes (0 = keep source rate).
	SampleRate int
	// Channels sets -ac for re-encodes (0 = keep source channels).
	Channels int
	// Timeout bounds the ffmpeg run; zero uses a 10-minute default.
	Timeout time.Duration
	// OnPlan, when set, is called with the plan before ffmpeg starts.
	OnPlan func(ExtractAudioPlan)
}

// ExtractAudioPlan is the chosen extraction strategy.
type ExtractAudioPlan struct {
	Action string // ExtractAudioActionCopy or ExtractAudioActionTranscode
	Reason string
	// Encoder is the ffmpeg encoder used for re-encodes ("" for copy).
	Encoder string
	// SourceCodec is the probed source audio codec ("" when unknown).
	SourceCodec string
}

// String is a one-line summary suitable for logs.
func (p ExtractAudioPlan) String() string {
	return fmt.Sprintf("action=%s encoder=%q source=%q: %s", p.Action, p.Encoder, p.SourceCodec, p.Reason)
}

// audioCodecForPath infers the target audio codec from an output extension.
func audioCodecForPath(path string) string {
	ext := strings.ToLower(path)
	switch {
	case strings.HasSuffix(ext, ".m4a"), strings.HasSuffix(ext, ".aac"), strings.HasSuffix(ext, ".mp4"):
		return "aac"
	case strings.HasSuffix(ext, ".mp3"):
		return "mp3"
	case strings.HasSuffix(ext, ".opus"), strings.HasSuffix(ext, ".ogg"), strings.HasSuffix(ext, ".oga"):
		return "opus"
	case strings.HasSuffix(ext, ".flac"):
		return "flac"
	case strings.HasSuffix(ext, ".wav"):
		return "pcm_s16le"
	default:
		return ""
	}
}

// audioEncoderForMode maps a requested mode to (sourceCodecTarget, encoder).
func audioEncoderForMode(mode AudioCodecMode) (target, encoder string) {
	switch mode {
	case AudioModeAAC:
		return "aac", "aac"
	case AudioModeMP3:
		return "mp3", "libmp3lame"
	case AudioModeOpus:
		return "opus", "libopus"
	case AudioModeFLAC:
		return "flac", "flac"
	default:
		return "", ""
	}
}

// audioEncoderForCodec maps an inferred target codec to its ffmpeg encoder.
func audioEncoderForCodec(codec string) string {
	switch codec {
	case "aac":
		return "aac"
	case "mp3":
		return "libmp3lame"
	case "opus":
		return "libopus"
	case "flac":
		return "flac"
	case "pcm_s16le":
		return "pcm_s16le"
	default:
		return ""
	}
}

// DecideExtractAudioPlan picks copy vs re-encode from probed facts. Pure.
// facts is the probed source (may be unprobed when probing failed).
func DecideExtractAudioPlan(opts ExtractAudioOptions, facts SourceFacts) ExtractAudioPlan {
	plan := ExtractAudioPlan{SourceCodec: facts.AudioCodec}
	if !facts.Probed || !facts.HasAudio {
		plan.Action = ExtractAudioActionTranscode
		plan.Reason = "source audio unknown; re-encoding (ffmpeg will error if absent)"
		_, plan.Encoder = audioEncoderForMode(opts.Mode)
		if plan.Encoder == "" {
			plan.Encoder = audioEncoderForCodec(audioCodecForPath(opts.OutputPath))
		}
		if plan.Encoder == "" {
			plan.Encoder = "aac"
		}
		return plan
	}
	resample := opts.SampleRate > 0 || opts.Channels > 0
	switch opts.Mode {
	case AudioModeCopy:
		if resample {
			plan.Action = ExtractAudioActionTranscode
			plan.Reason = "resample requested; cannot stream-copy"
			plan.Encoder = audioEncoderForCodec(audioCodecForPath(opts.OutputPath))
			if plan.Encoder == "" {
				plan.Encoder = "aac"
			}
			return plan
		}
		plan.Action = ExtractAudioActionCopy
		plan.Reason = "explicit copy requested"
		return plan
	case AudioModeAAC, AudioModeMP3, AudioModeOpus, AudioModeFLAC:
		target, enc := audioEncoderForMode(opts.Mode)
		plan.Encoder = enc
		if facts.AudioCodec == target && !resample && opts.BitrateKbps == 0 {
			plan.Action = ExtractAudioActionCopy
			plan.Reason = fmt.Sprintf("source already %s", target)
			plan.Encoder = ""
			return plan
		}
		plan.Action = ExtractAudioActionTranscode
		plan.Reason = fmt.Sprintf("re-encode to %s requested", target)
		return plan
	default: // Auto
		target := audioCodecForPath(opts.OutputPath)
		if target == "" {
			plan.Action = ExtractAudioActionTranscode
			plan.Encoder = "aac"
			plan.Reason = "unknown output extension; defaulting to AAC"
			return plan
		}
		plan.Encoder = audioEncoderForCodec(target)
		if facts.AudioCodec == target && !resample && opts.BitrateKbps == 0 {
			plan.Action = ExtractAudioActionCopy
			plan.Reason = fmt.Sprintf("source already %s", target)
			plan.Encoder = ""
			return plan
		}
		plan.Action = ExtractAudioActionTranscode
		plan.Reason = fmt.Sprintf("source %s ≠ target %s (or resample/bitrate requested)", facts.AudioCodec, target)
		return plan
	}
}

// ValidateExtractAudioOptions rejects settings that cannot be applied.
func ValidateExtractAudioOptions(opts ExtractAudioOptions) error {
	if err := probe.ValidateHTTPHeaders(opts.Input.UserAgent, opts.Input.Headers); err != nil {
		return err
	}
	switch opts.Mode {
	case AudioModeAuto, AudioModeCopy, AudioModeAAC, AudioModeMP3, AudioModeOpus, AudioModeFLAC:
	default:
		return fmt.Errorf("extract audio: unknown mode %q", string(opts.Mode))
	}
	if opts.BitrateKbps < 0 {
		return fmt.Errorf("extract audio: BitrateKbps must not be negative")
	}
	if opts.SampleRate < 0 {
		return fmt.Errorf("extract audio: SampleRate must not be negative")
	}
	if opts.Channels < 0 || opts.Channels > 32 {
		return fmt.Errorf("extract audio: Channels out of range (0=keep, 1..32)")
	}
	if opts.OutputPath == "" {
		return fmt.Errorf("extract audio: OutputPath is required")
	}
	if opts.Input.URL == "" {
		return fmt.Errorf("extract audio: Input URL is required")
	}
	return nil
}

// ExtractAudioRequirements gates ExtractAudio on audio encoders being present.
// Copy-only use still needs an encoder available for the re-encode fallback,
// so the op requires at least the native AAC encoder at registration time;
// per-request encoder checks happen in ExtractAudio itself.
func ExtractAudioRequirements() RequirementSet {
	return RequirementSet{
		NeedsEncode: true,
		MinProfile:  capabilities.BuildFull,
		Protocols:   []string{"file", "tcp"},
	}
}

// BuildExtractAudioArgs returns the ffmpeg argv for a resolved plan.
func BuildExtractAudioArgs(runner *ffexec.Runner, opts ExtractAudioOptions, plan ExtractAudioPlan) []string {
	args := []string{"-hide_banner", "-nostats"}
	args = appendInputFlags(args, runner, opts.Input, nil, nil)
	args = append(args, "-i", opts.Input.URL)
	args = append(args, "-map", "0:a:0", "-vn")
	if plan.Action == ExtractAudioActionCopy {
		args = append(args, "-c:a", "copy")
	} else {
		enc := plan.Encoder
		if enc == "" {
			enc = "aac"
		}
		args = append(args, "-c:a", enc)
		if opts.BitrateKbps > 0 && enc != "flac" {
			args = append(args, "-b:a", fmt.Sprintf("%dk", opts.BitrateKbps))
		}
		if opts.SampleRate > 0 {
			args = append(args, "-ar", fmt.Sprintf("%d", opts.SampleRate))
		}
		if opts.Channels > 0 {
			args = append(args, "-ac", fmt.Sprintf("%d", opts.Channels))
		}
	}
	args = append(args, "-y", opts.OutputPath)
	return args
}

// ExtractAudio extracts the first audio stream to OutputPath.
func ExtractAudio(ctx context.Context, runner *ffexec.Runner, caps *capabilities.Capabilities, opts ExtractAudioOptions) (ExtractAudioPlan, error) {
	if err := ValidateExtractAudioOptions(opts); err != nil {
		return ExtractAudioPlan{}, err
	}
	// Probe for the plan. Include HTTP headers so gated sources probe like
	// the encode itself will.
	info, perr := probe.ProbeStream(ctx, runner, probe.ProbeStreamOptions{
		URL: opts.Input.URL, StreamType: opts.Input.StreamType,
		UserAgent: opts.Input.UserAgent, Headers: opts.Input.Headers,
	})
	facts := SourceFactsFromProbe(info, perr)
	plan := DecideExtractAudioPlan(opts, facts)
	if plan.Action == ExtractAudioActionTranscode && plan.Encoder != "" && caps != nil {
		if !caps.EncoderAvailable(plan.Encoder) {
			return plan, fmt.Errorf("extract audio: encoder %q not available on this ffmpeg build", plan.Encoder)
		}
	}
	if opts.OnPlan != nil {
		opts.OnPlan(plan)
	}
	args := BuildExtractAudioArgs(runner, opts, plan)
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = 10 * time.Minute
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	_, err := runner.RunFFmpeg(pctx, args...)
	return plan, err
}
