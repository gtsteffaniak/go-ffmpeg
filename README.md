# go-ffmpeg

A Go **task wrapper** around FFmpeg and FFprobe. A developer defines the task (probe, transcode, HLS segment, screenshot), then the library picks the right encoders, flags, and hardware support that best suits the task. This way a developer can use all of ffmpeg's features without studying argv archaeology or keeping up-to-date with release notes.

## Why go-ffmpeg

Most FFmpeg wrappers still expect you to know demuxers, bitstream filters, rate-control presets, and hardware quirks. go-ffmpeg is a **friendly dev interface** for common media tasks:

1. **Seamless capability support with fallback** — Startup (or lazy) detection learns what the host ffmpeg actually supports. Unsupported codecs, missing HW encoders, or stripped distro builds degrade gracefully instead of failing opaquely at runtime.
2. **Task-optimized flags** — Each operation (`Transcode`, `HLSSegment`, `Screenshot`, …) maps typed options to the right ffmpeg flags for that job. No hand-rolling `-movflags`, `-readrate`, or fMP4 fragment options per call site.
3. **Hardware-aware command selection** — One-shot layered encoder detection at startup (binary link type, host prerequisites, functional encode probes) with actionable error codes; no runtime re-probe or automatic retry on transcode failure. See [docs/hardware-detection.md](docs/hardware-detection.md).
4. **Support matrix, reports, and testing** — `go-ffmpeg` CLI emits human or JSON capability reports. CI runs unit, race, integration, and HLS fixture matrices across software and hardware paths so behavior stays pinned.
5. **Plex-class transcoding and HLS** — Deep support for browser MSE playback: fMP4 segment timelines, `tfdt` alignment, continuous disk-cache HLS, remux/copy/transcode pipelines, and watch-while-transcode pacing — the features streaming servers need, without mastering ffmpeg internals.

## Tasks

- Probe streams, duration, dimensions, subtitles
- Single-frame capture (JPEG/WebP/PNG) to files or `io.Writer`, plus thumbnail sprite sheets (WebVTT-ready)
- Transcode, segmented record, live fMP4 to `io.Writer`
- **Audio extract** (copy or AAC/MP3/Opus/FLAC re-encode) and **HLS VOD download** (archive a playlist to one file)
- **HLS** for browser playback (on-demand fMP4 segments + continuous disk cache) — Plex/Jellyfin-class depth
- Timelapse compile
- Startup **capability detection** (encoders, HW backends, enabled operations)

Requires **ffmpeg 5.0+** and **ffprobe** on `PATH` or via config.

## Install

```bash
go get github.com/gtsteffaniak/go-ffmpeg
go install github.com/gtsteffaniak/go-ffmpeg/cmd/go-ffmpeg@latest
```

## Quick start

```go
package main

import (
    "context"
    "fmt"
    "log"

    ffmpeg "github.com/gtsteffaniak/go-ffmpeg"
)

func main() {
    ctx := context.Background()
    svc, err := ffmpeg.New(ctx, ffmpeg.Config{
        FFmpegPath: "/usr/local/bin", // directory or binary path
    })
    if err != nil {
        log.Fatal(err)
    }

    if err := svc.CaptureFrameFile(ctx, "frame.jpg", ffmpeg.FrameOptions{
        Input:   ffmpeg.InputSource{URL: "video.mp4", StreamType: ffmpeg.StreamFile},
        Quality: 85,
    }); err != nil {
        log.Fatal(err)
    }

    fmt.Println("supported:", svc.SupportedOps())
}
```

## GPU and hardware (zero config)

A zero-value `ffmpeg.Config{}` (and `GPUSelector` / `DeviceSelection` at their zero values) uses **`GPUAuto`**: go-ffmpeg detects every backend, orders devices **integrated/SoC → discrete → software**, walks that chain per job, and falls back automatically. No `ListDevices()` call is required.

```go
// Preferred hierarchy out of the box — same as GPUAuto / ParseGPUSelector("auto")
svc, err := ffmpeg.New(ctx, ffmpeg.Config{})
```

Discrete GPUs first when you want maximum encode throughput:

```go
svc, err := ffmpeg.New(ctx, ffmpeg.Config{
    DevicePreference: ffmpeg.PreferDiscrete,
})
```

Pin a specific device and ordered fallbacks (admin UIs may use `ListDevices()` to populate dropdowns):

```go
svc, err := ffmpeg.New(ctx, ffmpeg.Config{
    DeviceSelection: ffmpeg.DeviceSelection{
        Primary:   ffmpeg.GPUByName("NVIDIA GeForce RTX 3050 Laptop GPU"),
        Fallbacks: []ffmpeg.GPUSelector{{Kind: ffmpeg.GPUIntegrated}},
    },
})
```

`GPUIntegrated`, `GPUDiscrete`, `GPUByRenderNode`, and `GPUSoftware` still scope to one device when set on `GPUSelector`. YAML strings: `ParseGPUSelector("auto")`. Details: [docs/hardware.md](docs/hardware.md).

## Frame capture

`CaptureFrame` streams one encoded frame to any `io.Writer` (HTTP responses, buffers). `CaptureFrameFile` writes atomically via a temp file in the target directory (published with explicit mode `0644`). Position is explicit: zero `At` is the first frame (no hidden 10% default). Use `AtSec` or `AtPercent`, optional `DurationSec` to skip ffprobe, and `CaptureExact` for frame-accurate seeks. `Quality` is **1–100** (higher is better; default **85**).

```go
// Thumbnail at 25% when duration is already known
_ = svc.CaptureFrameFile(ctx, "thumb.jpg", ffmpeg.FrameOptions{
    Input:       ffmpeg.InputSource{URL: path, StreamType: ffmpeg.StreamFile},
    At:          ffmpeg.AtPercent(25),
    DurationSec: dur,
})

// MJPEG preview bytes for HTTP
_ = svc.CaptureFrame(ctx, w, ffmpeg.FrameOptions{
    Input: ffmpeg.InputSource{URL: path, StreamType: ffmpeg.StreamFile},
    At:    ffmpeg.AtPercent(10),
})
```

`Screenshot` and `VideoPreview` remain as deprecated wrappers (callable, but excluded from the advertised `EnabledOps` list and the capability report). See [docs/capture.md](docs/capture.md).

## Examples

Runnable programs under `examples/` (each is `go run ./examples/<name>`):

| Example | Task |
|---------|------|
| [`examples/basic`](examples/basic) | Probe + capability report |
| [`examples/capture-frame`](examples/capture-frame) | Single-frame capture |
| [`examples/sprite-sheet`](examples/sprite-sheet) | Tiled thumbnails + WebVTT |
| [`examples/transcode`](examples/transcode) | File transcode to H.264 MP4 |
| [`examples/hls`](examples/hls) | On-demand fMP4 HLS segment |
| [`examples/timelapse`](examples/timelapse) | Image sequence → MP4 |
| [`examples/convert-heic`](examples/convert-heic) | HEIC → JPEG |
| [`examples/extract-audio`](examples/extract-audio) | Audio stream → standalone audio file |
| [`examples/download-hls`](examples/download-hls) | HLS VOD playlist → single archive file |

Set `GOFFMPEG_FFMPEG_PATH`, `GOFFMPEG_FFPROBE_PATH`, and `GOFFMPEG_SKIP_HW=1` as needed. See each `main.go` for flags and env vars.

## Compatibility CLI

Inspect what your host ffmpeg supports before you ship — encoder matrix, HW backends, enabled operations, and version-gated flags:

```bash
go-ffmpeg                    # human-readable capability report
go-ffmpeg -json -o report.json
go-ffmpeg -skip-hw-tests     # CI / headless
```

## Testing

```bash
make setup             # pre-commit hooks + dev requirement checks (first-time)
make test              # unit tests (ffmpeg required on PATH or GOFFMPEG_*_PATH)
make test-race
make test-ffmpeg-matrix       # all versions in docker/versions (parallel, matches CI/pre-push)
make test-integration-docker  # full integration in docker (ffmpeg 8.1.2)
make test-hls-docker          # HLS harness in docker (ffmpeg 8.1.2)
make test-integration  # host ffmpeg + sample video
make test-hls          # HLS harness + fixtures (see test/hls/README.md)
make report            # capability report in terminal
```

## Documentation

- API: [pkg.go.dev](https://pkg.go.dev/github.com/gtsteffaniak/go-ffmpeg)
- [docs/operations.md](docs/operations.md) — task-focused API and operation map
- [docs/capture.md](docs/capture.md) — frame capture and migration from Screenshot/VideoPreview
- [docs/hls.md](docs/hls.md) — Plex-class on-demand and continuous HLS
- [docs/hardware-detection.md](docs/hardware-detection.md) — layered HW probe pipeline, error codes, platform matrix
- [docs/hardware.md](docs/hardware.md) — GPU selection, backends, and HW fallback
- [docs/ffmpeg-versions.md](docs/ffmpeg-versions.md) — version gates and build matrix
- [docs/security.md](docs/security.md) — caller responsibilities
- [CONTRIBUTING.md](CONTRIBUTING.md) — how to add operations and tests

The HLS benchmark dashboard (`make test-hls` → `make serve-report`) is a **developer harness**, not the public API.

## Security

Caller-controlled URLs and paths are passed to ffmpeg. Validate untrusted input; be aware of SSRF via ffmpeg protocols and concat demuxer risks. The library invokes argv directly (no shell).

## License

MIT — see [LICENSE](LICENSE).
