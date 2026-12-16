package ops

import (
	"testing"

	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

func TestUseVideoCopy(t *testing.T) {
	t.Parallel()
	eac3 := probe.StreamInfo{HasVideo: true, VideoCodec: "h264", AudioCodec: "eac3", Height: 1080}
	pipeline := HLSPipelineOptions{}
	if !UseVideoCopy(eac3, pipeline) {
		t.Fatal("default pipeline should use video copy for h264+eac3")
	}
	pipeline.ForceVideoTranscode = true
	if UseVideoCopy(eac3, pipeline) {
		t.Fatal("forced transcode should not use video copy")
	}
}

func TestCanFMP4StreamCopy(t *testing.T) {
	t.Parallel()
	if !CanFMP4StreamCopy(probe.StreamInfo{HasVideo: true, VideoCodec: "h264", AudioCodec: "aac"}) {
		t.Fatal("h264+aac should remux")
	}
	if CanFMP4StreamCopy(probe.StreamInfo{HasVideo: true, VideoCodec: "h264", AudioCodec: "eac3"}) {
		t.Fatal("h264+eac3 should not remux")
	}
}

func TestNeedsFullVideoTranscode(t *testing.T) {
	t.Parallel()
	h264 := probe.StreamInfo{HasVideo: true, VideoCodec: "h264", AudioCodec: "aac", Height: 1080}
	if NeedsFullVideoTranscode(h264, HLSPipelineOptions{MaxHeight: 1080}) {
		t.Fatal("h264 at max height should not require transcode")
	}
	if !NeedsFullVideoTranscode(h264, HLSPipelineOptions{ForceVideoTranscode: true}) {
		t.Fatal("forced transcode should require full encode")
	}
	hevc := probe.StreamInfo{HasVideo: true, VideoCodec: "hevc", Height: 1080}
	if !NeedsFullVideoTranscode(hevc, HLSPipelineOptions{}) {
		t.Fatal("hevc should require transcode")
	}
}

func TestAV1VideoCopyOptIn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name      string
		video     string
		audio     string
		opts      HLSPipelineOptions
		remux     bool
		videoCopy bool
	}{
		{name: "default AV1", video: "av1", audio: "dts"},
		{name: "AV1 DTS", video: "av1", audio: "dts", opts: HLSPipelineOptions{AllowAV1VideoCopy: true}, videoCopy: true},
		{name: "AV1 AAC", video: "av1", audio: "aac", opts: HLSPipelineOptions{AllowAV1VideoCopy: true}, remux: true},
		{name: "AV1 silent", video: "av1", opts: HLSPipelineOptions{AllowAV1VideoCopy: true}, remux: true},
		{name: "forced encode", video: "av1", audio: "dts", opts: HLSPipelineOptions{AllowAV1VideoCopy: true, ForceVideoTranscode: true}},
		{name: "resize", video: "av1", audio: "aac", opts: HLSPipelineOptions{AllowAV1VideoCopy: true, MaxHeight: 720}},
		{name: "HEVC unchanged", video: "hevc", audio: "aac", opts: HLSPipelineOptions{AllowAV1VideoCopy: true}},
		{name: "H264 unchanged", video: "h264", audio: "dts", videoCopy: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := probe.StreamInfo{HasVideo: true, VideoCodec: tc.video, AudioCodec: tc.audio, Height: 1080}
			in := BuildHLSSegmentBuildInput(info, tc.opts)
			if in.Remux != tc.remux || in.VideoCopy != tc.videoCopy {
				t.Fatalf("remux=%v videoCopy=%v, want %v/%v", in.Remux, in.VideoCopy, tc.remux, tc.videoCopy)
			}
			if NeedsFullVideoTranscode(info, tc.opts) != (!tc.remux && !tc.videoCopy) {
				t.Fatal("inconsistent full transcode decision")
			}
		})
	}
}

func TestVODAudioPolicy(t *testing.T) {
	for _, tc := range []struct {
		codec          string
		present, remux bool
	}{
		{"", false, true}, {"", true, false}, {" AAC ", true, true}, {"ac3", true, false}, {"eac3", true, false}, {"opus", true, false}, {"mp3", true, false}, {"flac", true, false},
	} {
		info := probe.StreamInfo{HasVideo: true, VideoCodec: "h264", HasAudio: tc.present, AudioCodec: tc.codec}
		plan := BuildHLSSegmentBuildInput(info, HLSPipelineOptions{})
		if plan.Remux != tc.remux || plan.VideoCopy == tc.remux || CanH264VideoCopy(info) != plan.VideoCopy {
			t.Errorf("audio %q present=%t: %+v", tc.codec, tc.present, plan)
		}
	}
}

func TestNegotiatedVideoCopy(t *testing.T) {
	yes, no := true, false
	for _, codec := range []string{"hevc", "av1", "vp9", "h264"} {
		info := probe.StreamInfo{HasVideo: true, VideoCodec: codec, Height: 1080, HasAudio: true, AudioCodec: "eac3"}
		if !BuildHLSSegmentBuildInput(info, HLSPipelineOptions{VideoSupported: &yes}).VideoCopy {
			t.Errorf("%s must retain video and convert audio", codec)
		}
		for _, opts := range []HLSPipelineOptions{
			{VideoSupported: &no, AllowAV1VideoCopy: true},
			{VideoSupported: &yes, MaxHeight: 720},
			{VideoSupported: &yes, ForceVideoTranscode: true},
		} {
			if !NeedsFullVideoTranscode(info, opts) {
				t.Errorf("%s ignored constraint %+v", codec, opts)
			}
		}
	}
	for _, codec := range []string{"", "theora", "unknown-h264"} {
		if !NeedsFullVideoTranscode(probe.StreamInfo{HasVideo: true, VideoCodec: codec}, HLSPipelineOptions{VideoSupported: &yes}) {
			t.Errorf("unexpected copy for %q", codec)
		}
	}
}
