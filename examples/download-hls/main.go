// DownloadHLS archives a complete HLS VOD playlist to a single file.
//
// Usage:
//
//	URL=https://example.com/master.m3u8 OUTPUT=archive.m4a go run ./examples/download-hls
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"

	ffmpeg "github.com/gtsteffaniak/go-ffmpeg"
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func main() {
	playlist := flag.String("url", envOr("URL", ""), "HLS master or media playlist URL")
	output := flag.String("output", envOr("OUTPUT", "archive.m4a"), "output file path")
	userAgent := flag.String("user-agent", envOr("USER_AGENT", ""), "HTTP User-Agent for playlist + segments")
	referer := flag.String("referer", envOr("REFERER", ""), "HTTP Referer header")
	flag.Parse()
	if *playlist == "" {
		log.Fatal("set -url or URL env")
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
	res, err := svc.DownloadHLS(ctx, ffmpeg.DownloadHLSOptions{
		PlaylistURL: *playlist,
		OutputPath:  *output,
		UserAgent:   *userAgent,
		Headers:     headers,
		OnProgress: func(done, total int) {
			if done%25 == 0 || done == total {
				fmt.Printf("\rsegments %d/%d", done, total)
			}
		},
	})
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("\narchived %d segments (%.1fs) -> %s [%s]\n", res.Segments, res.TotalDuration, res.OutputPath, res.Concat.String())
}
