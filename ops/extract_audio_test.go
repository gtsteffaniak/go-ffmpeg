package ops_test

import (
	"strings"
	"testing"

	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/ops"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

func audioFacts(codec string) ops.SourceFacts {
	return ops.SourceFacts{Probed: true, HasAudio: true, AudioCodec: codec}
}

func TestDecideExtractAudioPlan(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		opts  ops.ExtractAudioOptions
		facts ops.SourceFacts
		want  string
	}{
		{"auto copy when codec matches", ops.ExtractAudioOptions{OutputPath: "out.m4a"}, audioFacts("aac"), ops.ExtractAudioActionCopy},
		{"auto transcode aac to mp3", ops.ExtractAudioOptions{OutputPath: "out.mp3"}, audioFacts("aac"), ops.ExtractAudioActionTranscode},
		{"auto copy mp3", ops.ExtractAudioOptions{OutputPath: "out.mp3"}, audioFacts("mp3"), ops.ExtractAudioActionCopy},
		{"explicit copy ignores mismatch", ops.ExtractAudioOptions{OutputPath: "out.mp3", Mode: ops.AudioModeCopy}, audioFacts("aac"), ops.ExtractAudioActionCopy},
		{"explicit copy with resample transcodes", ops.ExtractAudioOptions{OutputPath: "out.mp3", Mode: ops.AudioModeCopy, SampleRate: 44100}, audioFacts("aac"), ops.ExtractAudioActionTranscode},
		{"explicit mp3 copy when already mp3", ops.ExtractAudioOptions{OutputPath: "out.mp3", Mode: ops.AudioModeMP3}, audioFacts("mp3"), ops.ExtractAudioActionCopy},
		{"explicit mp3 transcodes from aac", ops.ExtractAudioOptions{OutputPath: "out.mp3", Mode: ops.AudioModeMP3}, audioFacts("aac"), ops.ExtractAudioActionTranscode},
		{"bitrate forces transcode even when codec matches", ops.ExtractAudioOptions{OutputPath: "out.mp3", Mode: ops.AudioModeMP3, BitrateKbps: 96}, audioFacts("mp3"), ops.ExtractAudioActionTranscode},
		{"unknown extension defaults aac transcode", ops.ExtractAudioOptions{OutputPath: "out.bin"}, audioFacts("aac"), ops.ExtractAudioActionTranscode},
		{"unprobed transcodes", ops.ExtractAudioOptions{OutputPath: "out.mp3"}, ops.SourceFacts{}, ops.ExtractAudioActionTranscode},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			plan := ops.DecideExtractAudioPlan(tc.opts, tc.facts)
			if plan.Action != tc.want {
				t.Fatalf("action = %q, want %q (reason: %s, encoder: %q)", plan.Action, tc.want, plan.Reason, plan.Encoder)
			}
			if plan.Reason == "" {
				t.Fatal("plan must explain the decision")
			}
			if plan.Action == ops.ExtractAudioActionTranscode && plan.Encoder == "" {
				t.Fatal("transcode plan must name an encoder")
			}
		})
	}
}

func TestBuildExtractAudioArgsCopy(t *testing.T) {
	t.Parallel()
	runner := &ffexec.Runner{}
	opts := ops.ExtractAudioOptions{
		Input:      ops.InputSource{URL: "in.mp4", StreamType: probe.StreamFile},
		OutputPath: "out.m4a",
	}
	args := ops.BuildExtractAudioArgs(runner, opts, ops.ExtractAudioPlan{Action: ops.ExtractAudioActionCopy})
	joined := strings.Join(args, " ")
	for _, want := range []string{"-map 0:a:0", "-vn", "-c:a copy", "out.m4a"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %q missing %q", joined, want)
		}
	}
}

func TestBuildExtractAudioArgsTranscodeMP3(t *testing.T) {
	t.Parallel()
	runner := &ffexec.Runner{}
	opts := ops.ExtractAudioOptions{
		Input:       ops.InputSource{URL: "in.mp4", StreamType: probe.StreamFile},
		OutputPath:  "out.mp3",
		BitrateKbps: 128,
		SampleRate:  44100,
		Channels:    2,
	}
	plan := ops.ExtractAudioPlan{Action: ops.ExtractAudioActionTranscode, Encoder: "libmp3lame"}
	args := ops.BuildExtractAudioArgs(runner, opts, plan)
	joined := strings.Join(args, " ")
	for _, want := range []string{"-c:a libmp3lame", "-b:a 128k", "-ar 44100", "-ac 2"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args %q missing %q", joined, want)
		}
	}
}

func TestBuildExtractAudioArgsHTTPHeaders(t *testing.T) {
	t.Parallel()
	runner := &ffexec.Runner{}
	opts := ops.ExtractAudioOptions{
		Input: ops.InputSource{
			URL: "https://example.com/stream.m3u8", StreamType: probe.StreamHLS,
			UserAgent: "TestAgent/1.0",
			Headers:   map[string]string{"Referer": "https://example.com/"},
		},
		OutputPath: "out.m4a",
	}
	args := ops.BuildExtractAudioArgs(runner, opts, ops.ExtractAudioPlan{Action: ops.ExtractAudioActionCopy})
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-user_agent TestAgent/1.0") {
		t.Fatalf("missing -user_agent: %q", joined)
	}
	if !strings.Contains(joined, "Referer: https://example.com/") {
		t.Fatalf("missing -headers Referer: %q", joined)
	}
	// Headers must precede -i.
	if strings.Index(joined, "-user_agent") > strings.Index(joined, "-i ") && strings.Contains(joined, "-i ") {
		t.Fatalf("-user_agent must precede -i: %q", joined)
	}
}

func TestValidateExtractAudioOptions(t *testing.T) {
	t.Parallel()
	base := ops.ExtractAudioOptions{
		Input:      ops.InputSource{URL: "in.mp4", StreamType: probe.StreamFile},
		OutputPath: "out.m4a",
	}
	if err := ops.ValidateExtractAudioOptions(base); err != nil {
		t.Fatalf("valid opts rejected: %v", err)
	}
	bad := base
	bad.Mode = ops.AudioCodecMode("bogus")
	if err := ops.ValidateExtractAudioOptions(bad); err == nil {
		t.Fatal("unknown mode must be rejected")
	}
	bad = base
	bad.Input.Headers = map[string]string{"X-Evil": "a\r\nInjected: 1"}
	if err := ops.ValidateExtractAudioOptions(bad); err == nil {
		t.Fatal("CRLF header value must be rejected")
	}
	bad = base
	bad.OutputPath = ""
	if err := ops.ValidateExtractAudioOptions(bad); err == nil {
		t.Fatal("empty OutputPath must be rejected")
	}
}
