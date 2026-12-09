// ExtractAudio pulls the first audio stream out of a media file/URL.
//
// Usage:
//
//	INPUT=in.mp4 OUTPUT=out.mp3 BITRATE=128 go run ./examples/extract-audio
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"strconv"
	"strings"

	ffmpeg "github.com/gtsteffaniak/go-ffmpeg"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	input := flag.String("input", envOr("INPUT", "input.mp4"), "input media path or URL")
	output := flag.String("output", envOr("OUTPUT", "audio.m4a"), "output audio path (extension selects codec in auto mode)")
	bitrate := flag.Int("bitrate", 0, "audio bitrate kbps for re-encodes (0=auto)")
	mode := flag.String("mode", "", "auto|copy|aac|mp3|opus|flac")
	userAgent := flag.String("user-agent", envOr("USER_AGENT", ""), "HTTP User-Agent")
	referer := flag.String("referer", envOr("REFERER", ""), "HTTP Referer header")
	flag.Parse()

	kbps, _ := strconv.Atoi(envOr("BITRATE", "0"))
	if *bitrate > 0 {
		kbps = *bitrate
	}

	ctx := context.Background()
	svc, err := ffmpeg.New(ctx, ffmpeg.Config{
		FFmpegPath:  os.Getenv("GOFFMPEG_FFMPEG_PATH"),
		FFprobePath: os.Getenv("GOFFMPEG_FFPROBE_PATH"),
		SkipHWTests: os.Getenv("GOFFMPEG_SKIP_HW") == "1",
	})
	if err != nil {
		log.Fatal(err)
	}

	headers := map[string]string{}
	if *referer != "" {
		headers["Referer"] = *referer
	}
	streamType := ffmpeg.StreamFile
	if strings.HasPrefix(*input, "http://") || strings.HasPrefix(*input, "https://") {
		streamType = ffmpeg.StreamHLS
	}
	plan, err := svc.ExtractAudio(ctx, ffmpeg.ExtractAudioOptions{
		Input:       ffmpeg.InputSource{URL: *input, StreamType: streamType, UserAgent: *userAgent, Headers: headers},
		OutputPath:  *output,
		Mode:        ffmpeg.AudioCodecMode(*mode),
		BitrateKbps: kbps,
	})
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("done: %s", plan.String())
}
