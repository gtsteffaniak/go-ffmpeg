# Operations

go-ffmpeg exposes **tasks**, not ffmpeg primitives. Each method accepts a typed options struct; the library chooses encoders, hardware paths, and the optimized flag set for that operation. When the host lacks a codec or HW backend, capability detection reports why and operations fall back or return `ErrUnsupported` before spawning ffmpeg.

High-level tasks on `Service`:

| Task | Service method | Notes |
|------|----------------|-------|
| Probe stream | `ProbeStream`, `ProbeFile` | RTSP, HLS, file, HTTP |
| Video configuration | `ProbeStream` with `VideoConfigurationOnly` | Local file, v:0 only. Empty `VideoCodecString` means unknown. Use the normal probe for audio and duration. |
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
| HLS video selection | `BuildHLSSegmentBuildInput` | Set `HLSPipelineOptions.VideoSupported` for the probed H.264, HEVC, AV1 or VP9 track. Nil keeps the v1 defaults. Only AAC is copied alongside video. |
| HLS continuous | `StartHLSContinuous` | Long-running `-f hls` disk cache |
| Timelapse | `TimelapseCompile` | Concat list → video (re-encode) |
| Concat | `ConcatMedia` | Joins files; stream-copies when inputs match, re-encodes otherwise (or when `Width`/`Height`/`FPS` are set). Returns the `ConcatPlan` |
| Subtitles | `DetectSubtitles`, `ExtractSubtitle` | WebVTT extract |

Unsupported operations return `ErrUnsupported` with reasons from capability detection. Unsupported profiles return `ErrProfileUnsupported` before ffmpeg runs.

**Deprecated operations are not advertised.** `ops` marks `Screenshot` and `VideoPreview` as deprecated (`Operation.Deprecated() bool` / `ops.IsDeprecated`). They are still registered and `ops.Supported` still evaluates their requirements, so existing callers keep working, but `EvaluateOps` excludes them from `Capabilities.EnabledOps` / `DisabledOps` and records them in `Capabilities.DeprecatedOps`. The capability report therefore lists them only under a separate **Operations deprecated** line (not under **Operations enabled**).

More high-level jobs (additional convert paths, audio extract, etc.) follow the same pattern: options struct → `ops` → register → `Service` method.
