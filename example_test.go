package ffmpeg_test

import (
	"context"
	"fmt"
	"io"
	"os"

	ffmpeg "github.com/gtsteffaniak/go-ffmpeg"
)

func ExampleNew() {
	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{
		FFmpegPath: "/usr/local/bin",
	})
	if err != nil {
		panic(err)
	}
	_ = svc.SupportedOps()
}

func ExampleService_ProbeFile() {
	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{})
	if err != nil {
		panic(err)
	}
	info, err := svc.ProbeFile(ctx, "video.mp4")
	if err != nil {
		panic(err)
	}
	_ = info.VideoCodec
}

func ExampleService_CaptureFrameFile() {
	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{SkipHWTests: true})
	if err != nil {
		panic(err)
	}
	err = svc.CaptureFrameFile(ctx, "frame.jpg", ffmpeg.FrameOptions{
		Input:   ffmpeg.InputSource{URL: "video.mp4", StreamType: ffmpeg.StreamFile},
		Quality: 85,
	})
	if err != nil {
		panic(err)
	}
}

func ExampleService_Transcode() {
	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{SkipHWTests: true})
	if err != nil {
		panic(err)
	}
	err = svc.Transcode(ctx, ffmpeg.TranscodeOptions{
		Input:      ffmpeg.InputSource{URL: "input.mkv", StreamType: ffmpeg.StreamFile},
		OutputPath: "output.mp4",
		Profile: ffmpeg.VideoProfile{
			Codec: ffmpeg.CodecH264,
		},
	})
	if err != nil {
		panic(err)
	}
}

func ExampleService_HLSSegmentMedia() {
	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{SkipHWTests: true})
	if err != nil {
		panic(err)
	}
	err = svc.HLSSegmentMedia(ctx, io.Discard, ffmpeg.HLSSegmentOptions{
		Input:            ffmpeg.InputSource{URL: "video.mp4", StreamType: ffmpeg.StreamFile},
		StartSec:         4,
		MediaTimelineSec: 4,
		DurationSec:      4,
		Profile:          ffmpeg.VideoProfile{Codec: ffmpeg.CodecH264},
	})
	if err != nil {
		panic(err)
	}
}

func ExampleService_TimelapseCompile() {
	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{SkipHWTests: true})
	if err != nil {
		panic(err)
	}
	listPath := os.Getenv("TIMELAPSE_LIST")
	if listPath == "" {
		listPath = "frames.txt"
	}
	err = svc.TimelapseCompile(ctx, ffmpeg.TimelapseCompileOptions{
		ConcatListPath: listPath,
		OutputPath:     "timelapse.mp4",
		Profile:        ffmpeg.VideoProfile{Codec: ffmpeg.CodecH264},
	})
	if err != nil {
		panic(err)
	}
}

func ExampleService_ConvertHEIC() {
	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{SkipHWTests: true})
	if err != nil {
		panic(err)
	}
	err = svc.ConvertHEIC(ctx, ffmpeg.ConvertHEICOptions{
		InputPath:  "photo.heic",
		OutputPath: "photo.jpg",
		Quality:    90,
	})
	if err != nil {
		panic(err)
	}
}

func ExampleBuildHLSSegmentBuildInput_av1() {
	info := ffmpeg.StreamInfo{HasVideo: true, VideoCodec: "av1", HasAudio: true, AudioCodec: "ac3"}
	// Existing v1 callers can opt in for AV1 without enabling other codecs.
	opts := ffmpeg.HLSPipelineOptions{AllowAV1VideoCopy: true}
	plan := ffmpeg.BuildHLSSegmentBuildInput(info, opts)
	fmt.Println(plan.VideoCopy, plan.Remux)
	info.VideoCodec = "hevc"
	plan = ffmpeg.BuildHLSSegmentBuildInput(info, opts)
	fmt.Println(plan.VideoCopy, plan.Remux)
	// Output:
	// true false
	// false false
}

func ExampleBuildHLSSegmentBuildInput_videoSupport() {
	supported := true
	info := ffmpeg.StreamInfo{HasVideo: true, VideoCodec: "hevc", HasAudio: true, AudioCodec: "eac3"}
	plan := ffmpeg.BuildHLSSegmentBuildInput(info, ffmpeg.HLSPipelineOptions{VideoSupported: &supported})
	fmt.Println(plan.VideoCopy, plan.Remux)
	// Output: true false
}

func ExampleService_ProbeStream_videoConfiguration() {
	svc, err := ffmpeg.New(context.Background(), ffmpeg.Config{})
	if err != nil {
		return
	}
	info, err := svc.ProbeStream(context.Background(), ffmpeg.ProbeStreamOptions{
		URL: "movie.mkv", StreamType: ffmpeg.StreamFile, VideoConfigurationOnly: true,
	})
	if err == nil && info.VideoCodecString != "" {
		fmt.Println(info.VideoCodecString)
	}
}
