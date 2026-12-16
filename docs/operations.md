# Operations

go-ffmpeg exposes **tasks**, not ffmpeg primitives. Each method accepts a typed options struct; the library chooses encoders, hardware paths, and the optimized flag set for that operation. When the host lacks a codec or HW backend, capability detection reports why and operations fall back or return `ErrUnsupported` before spawning ffmpeg.

High-level tasks on `Service`:

| Task | Service method | Notes |
|------|----------------|-------|
| Probe stream | `ProbeStream`, `ProbeFile` | RTSP, HLS, file, HTTP |
| Duration / dimensions | `GetMediaDuration`, `GetImageDimensions` | ffprobe |
| Frame capture | `CaptureFrame`, `CaptureFrameFile` | JPEG/WebP/PNG to `io.Writer` or file (atomic); `AtSec` / `AtPercent`, fast or exact seek |
| Screenshot | `Screenshot` | **Deprecated** — use `CaptureFrameFile`; kept for compatibility, not advertised |
| Preview | `VideoPreview` | **Deprecated** — use `CaptureFrame` (MJPEG); kept for compatibility, not advertised |
| Sprite sheet | `SpriteSheet` | Tiled JPEG/WebP + optional WebVTT; one ffmpeg pass; HW decode when configured |
| Convert | `ConvertHEIC` | HEIC/HEIF → JPEG; more formats planned |
| Transcode | `Transcode` | `VideoProfile` + optional decode profile |
| Segmented record | `SegmentRecord` | MP4 segments. Intent API: `Mode` (`RecordAuto` probes and copies a compatible source, otherwise transcodes; `RecordCopy`; `RecordTranscode`), `AlignSegmentsToClock`, `Fragmented`, `AudioCodec` (`""`/`aac`/`copy`), `HardwareDecode`, and `OnPlan` to log the chosen `SegmentPlan` |
| Live fMP4 | `FMP4StreamCopy`, `FMP4Transcode` | Stream to `io.Writer` |
| HLS on-demand | `HLSSegment`, `HLSInitAndSegment`, `HLSSegmentMedia` | fMP4 fragments for MSE |
| HLS continuous | `StartHLSContinuous` | Long-running `-f hls` disk cache |
| Timelapse | `TimelapseCompile` | Concat list → video (re-encode) |
| Concat | `ConcatMedia` | Joins files; stream-copies when inputs match, re-encodes otherwise (or when `Width`/`Height`/`FPS` are set). Returns the `ConcatPlan` |
| Subtitles | `DetectSubtitles`, `ExtractSubtitle` | WebVTT extract |
| Extract audio | `ExtractAudio` | First audio stream to standalone file; copy or re-encode (AAC/MP3/Opus/FLAC) with typed bitrate/rate/channels; returns `ExtractAudioPlan` |
| Download HLS VOD | `DownloadHLS` | Archive a complete master/media playlist: bounded-concurrency segment fetch + retries, then join (lossless binary join for contiguous TS, demuxer otherwise). Live playlists rejected |

Unsupported operations return `ErrUnsupported` with reasons from capability detection. Unsupported profiles return `ErrProfileUnsupported` before ffmpeg runs.

**Deprecated operations are not advertised.** `ops` marks `Screenshot` and `VideoPreview` as deprecated (`Operation.Deprecated() bool` / `ops.IsDeprecated`). They are still registered and `ops.Supported` still evaluates their requirements, so existing callers keep working, but `EvaluateOps` excludes them from `Capabilities.EnabledOps` / `DisabledOps` and records them in `Capabilities.DeprecatedOps`. The capability report therefore lists them only under a separate **Operations deprecated** line (not under **Operations enabled**).

More high-level jobs (additional convert paths, etc.) follow the same pattern: options struct → `ops` → register → `Service` method.

### HTTP input headers

`InputSource.UserAgent` and `InputSource.Headers` are passed to ffmpeg as
`-user_agent` / `-headers` for `hls`/`http`/`https` inputs (see
`probe.ValidateHTTPHeaders` — values must not contain CR/LF). `ProbeStreamOptions`
carries the same fields. This covers CDN-gated sources that require a browser
User-Agent or Referer on playlist and segment requests.
