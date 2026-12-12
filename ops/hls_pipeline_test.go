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

func TestNegotiatedFMP4Copy(t *testing.T) {
	yes, no := true, false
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
		{name: "AV1 DTS", video: "av1", audio: "dts", opts: HLSPipelineOptions{VideoSupported: &yes}, videoCopy: true},
		{name: "AV1 AAC", video: "av1", audio: "aac", opts: HLSPipelineOptions{VideoSupported: &yes}, remux: true},
		{name: "AV1 silent", video: "av1", opts: HLSPipelineOptions{VideoSupported: &yes}, remux: true},
		{name: "forced encode", video: "av1", audio: "dts", opts: HLSPipelineOptions{VideoSupported: &yes, ForceVideoTranscode: true}},
		{name: "resize", video: "av1", audio: "aac", opts: HLSPipelineOptions{VideoSupported: &yes, MaxHeight: 720}},
		{name: "HEVC accepted", video: "hevc", audio: "aac", opts: HLSPipelineOptions{VideoSupported: &yes}, remux: true},
		{name: "VP9 Opus", video: "vp9", audio: "opus", opts: HLSPipelineOptions{VideoSupported: &yes, AudioSupported: &yes}, remux: true},
		{name: "reject AVC", video: "h264", audio: "aac", opts: HLSPipelineOptions{VideoSupported: &no}},
		{name: "reject AAC", video: "h264", audio: "aac", opts: HLSPipelineOptions{AudioSupported: &no}, videoCopy: true},
		{name: "reject unsupported mux", video: "theora", audio: "aac", opts: HLSPipelineOptions{VideoSupported: &yes}},
		{name: "reject DTS mux", video: "h264", audio: "dts", opts: HLSPipelineOptions{AudioSupported: &yes}, videoCopy: true},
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
