# Changelog

## v1.7.0

### Added

- Motion detection task: `Service.DetectMotion` (`MotionDetectOptions` → `MotionResult`). Software decode is enforced so analysis filters never receive hardware surfaces; `StartSec` is added back to event times; bounded windows and live inputs skip duration ffprobe; invalid crop rectangles and reversed `EndSec` windows are rejected. One decode-only ffmpeg pass (`fps`, optional `crop`, `scale`, `format=gray`, `tblend=difference`, `signalstats`, `metadata=print`) measures the mean luma difference between consecutive samples and returns merged `MotionEvent` spans. Options cover sample rate, analysis width, threshold, minimum event duration, merge gap, bounded `StartSec`/`EndSec`, RTSP input tuning, and a normalized `MotionCrop` zone (`{X,Y,W,H}` in 0–1) applied **before** scaling so a UI-picked rectangle restricts analysis.
- `ops.BuildMotionFilter` and `ops.ResolveMotionDefaults` for callers that need to persist or display the exact analysis settings.
- `DetectMotion` capability registered in `ops`; `crop`, `tblend`, `signalstats` and `metadata` added to `KnownFilters`, so capability reports explain missing analysis filters.

### Notes

- Motion analysis always uses software decode so grayscale analysis filters never receive hardware surfaces.
## Unreleased

### Changed

- NVENC failures from an FFmpeg build that requires a newer driver API classify as `nvenc_driver_too_old` (not `nvenc_unsupported_gpu`); probe detail prefers the NVENC API mismatch line over the lavfi testsrc banner.
- Detection smoke tests stay unscoped: all hardware backends are probed regardless of GPU selector; failed probes keep their real codes instead of `skipped: outside selected device`.
- When any Vulkan encode probe passes, Vulkan is appended to the encoder hierarchy (before software) unless `VulkanEncoder: off` or the selected device is software-only. Device selection tries Vulkan before software on the chain when Vulkan is in the hierarchy.
- Empty `VulkanEncoder` config means auto-include working Vulkan on GPU devices; only `off` opts out. Software-only selections stay on software encoders unless `VulkanEncoder` is explicitly `fallback` or `on`.

### Fixed

- Vulkan HLS transcode no longer passes `-filter_hw_device vk` twice (decode init + filter args or filter init + filter args), which made ffmpeg exit with "Only one filter device can be used."
- Choosing software-only ("CPU (software)") with the default `VulkanEncoder` auto mode no longer prepends Vulkan or selects `h264_vulkan`. Auto treats software-only as an explicit software choice. `VulkanEncoder: "fallback"` / `"on"` still includes Vulkan as the lowest-priority hardware backend.
- NVENC prerequisite check no longer reports `nvidia_libs_missing` inside a container on a WSL host just because `/usr/lib/wsl/lib` is absent. The NVIDIA Container Toolkit injects the libraries into the multiarch lib dir, so they are now resolved through the loader cache instead.

### Added

- `SegmentRecord` intent API: `SegmentRecordOptions.Mode` (`RecordAuto`, `RecordCopy`, `RecordTranscode`; zero value stays `RecordTranscode`), `AlignSegmentsToClock` (wall-clock segment boundaries, duration must divide 24h), `Fragmented` (playable in-progress segments), `AudioCodec` (`""`, `aac`, `copy`), `AudioBitrate`, `HardwareDecode`, and `OnPlan` callback receiving a `SegmentPlan` that explains each copy/transcode decision. `Profile.Codec = encode.CodecCopy` still requests a video copy. `ExtraInputArgs` and `ExtraOutputArgs` remain as escape hatches.
- `ConcatMedia` joins files, stream-copying when inputs share codecs, dimensions and stream layout, and re-encoding otherwise (or when `Width`/`Height`/`FPS` are set). It returns a `ConcatPlan`. The concat list file is managed internally.
- Pure decision helpers `DecideSegmentPlan`, `DecideConcatPlan`, `BuildSegmentRecordArgs`, `BuildConcatMediaArgs` and `BuildConcatList` are exported for tests and dry runs.
- `ExtractAudio` task: `Service.ExtractAudio` (`ExtractAudioOptions` → `ExtractAudioPlan`). Extracts the first audio stream to a standalone file, stream-copying when the source codec already matches the target (extension-inferred in auto mode) and re-encoding otherwise. Typed `Mode` (`auto`/`copy`/`aac`/`mp3`/`opus`/`flac`), `BitrateKbps`, `SampleRate`, and `Channels`; missing encoders fail before ffmpeg runs. `libopus` and `flac` added to the capability encoder matrix.
- `DownloadHLS` task: `Service.DownloadHLS` (`DownloadHLSOptions` → `DownloadHLSResult`). Archives a complete HLS VOD playlist (master → variant → chunklist) with bounded-concurrency segment downloads and retries, then joins. Contiguous MPEG-TS segments are binary-concatenated and remuxed once (sample-accurate; the concat/HLS demuxers drop ~50ms per join), other segment types use `ConcatMedia`. Live playlists (no `#EXT-X-ENDLIST`) and encrypted segments are rejected.
- HTTP input headers: `InputSource.UserAgent` / `InputSource.Headers` (and `ProbeStreamOptions` equivalents) are emitted as ffmpeg `-user_agent` / `-headers` for HLS/HTTP(S) inputs, validated via `probe.ValidateHTTPHeaders` (no CR/LF/NUL; RFC 9110 token names). Covers CDN-gated sources requiring browser UA/Referer.

## v1.6.0 (unreleased)

### Added

- Unified single-frame capture API: `Service.CaptureFrame` (stream to `io.Writer`) and `Service.CaptureFrameFile` (atomic write via temp file + rename).
- `FrameOptions` with `FramePosition` (`AtSec`, `AtPercent`), `CaptureAccuracy` (`CaptureFast`, `CaptureExact`), `FrameFormat` (JPEG, WebP, PNG), scaling, optional `CaptureLightProbe`, and RTSP input options.
- `CaptureFrame` capability in detection; legacy `Screenshot` and `VideoPreview` map to the same requirements.
- Documentation: [docs/capture.md](docs/capture.md) and README frame-capture section.

### Changed

- `Screenshot` and `VideoPreview` are thin wrappers over the capture core (deprecated; behavior preserved, including preview default seek at 10% when unset). Deprecated operations are no longer advertised: `ops` exposes `Operation.Deprecated()` / `ops.IsDeprecated`, `EvaluateOps` keeps them out of `EnabledOps`/`DisabledOps`, and `Capabilities.DeprecatedOps` + the capability report list them separately. They remain callable.
- Startup hardware warnings are de-duplicated through one source (`Capabilities.StartupHardwareWarnLines`): one `hardware probe:` line per distinct remediation and one `vulkan probe:` line naming every affected Vulkan encoder. `GPUPresentRemediationLogLines()` / `VulkanProbeWarnLines()` are now filtered views of the same source and can no longer duplicate text.
- Probe classification no longer promotes hardware capability limits or driver feature gaps to `gpu_present_driver_missing`. AV1 (and other missing NVENC codecs, e.g. Ampere) classify as `nvenc_unsupported_gpu`; Vulkan encode failures, including ENOSYS / `-38 Function not implemented` and `VK_KHR_video_encode_queue` gaps, classify as `vulkan_no_video_encode_driver`. WSL remediation is centralized and WSL-aware: it reports the missing NVIDIA Vulkan ICD and points at NVENC instead of a `/dev/dri` render node or a driver update.
- **Linux transcode fix:** with hardware decode, the VAAPI/D3D12 and NVENC encode filter graphs no longer feed GPU surfaces (`-hwaccel_output_format vaapi|cuda`) into software `scale`/`format` filters, which failed with `Impossible to convert between the formats ... src: vaapi|cuda` (HLS sessions then 503ed until the client timed out). VAAPI now uses `scale_vaapi` (also converting 10-bit to nv12 on the GPU), or `hwdownload,format=nv12` (`format=p010le` when `VideoDecodeProfile.BitDepth` is above 8, since hwdownload only transfers to the surface's own sw_format) when it is missing. NVENC uses `scale_cuda=...:format=nv12,hwdownload,format=nv12` (software nv12 frames reach the encoder, so `-pix_fmt yuv420p` stays valid); without `scale_cuda` the CUDA decoder args no longer set `-hwaccel_output_format cuda`, so frames reach the plain software graph in system memory. Sprite sheets follow the same rule. `scale_vaapi`, `scale_cuda` and `scale_qsv` are now probed as known filters. VAAPI hw decode no longer re-inits the `va` device in the filter args.
- New probe code `hw_codec_unsupported`: VAAPI `No usable encoding entrypoint` and QSV `Current codec type is unsupported` are hardware limits. QSV parameter-only rejections (for example AV1 on Intel Gen12) stay `unknown`, and are demoted to `hw_codec_unsupported` only when the classifier could not explain them (`EncoderProbeResult.OriginalCode == unknown`) and another encoder of the same backend passed its probe; genuine driver-init/permission/library failures are never demoted, so a working Intel iGPU no longer gets told to `pacman -S intel-media-driver`.
- Hardware capability limits are logged once at **info** via `Capabilities.StartupHardwareInfoLines()` (no install advice) instead of one warning per encoder. Probe `Detail` is now a single compact line (no `[x @ 0x...]` prefixes, no noise lines, cut at a word boundary), and the leaked "Not an OS or FFmpeg compile issue" hints were removed.
- `Service.Reload` now logs one hardware overview line from `Capabilities.HardwareSupportSummary()`, for example `hardware encode: VAAPI [h264 hevc], QSV [h264 hevc] | decode: h264 hevc av1 vp9 | no hw encode: av1 vp9 (GPU limit)`. It is `info` normally and `warn` only when support is incomplete for a driver-fixable reason (`... | missing driver: NVENC | fix: <install command>`). It replaces the separate `hw probes:`, capability-limit and per-encoder `hardware probe:` lines; Vulkan warnings are unchanged.
- Report/log polish: probe errors are cut at word boundaries (no `Curren...`), duplicate `[hardware] ...` summary lines are dropped from probe detail when a more specific error exists, and capability-report rows outside the selected device show only the `skipped` note instead of unrelated driver advice (for example Vulkan on an Intel iGPU).
- `VideoPreview` skips a duration ffprobe when `SeekSec` is set and `DurationSec` is unknown.
- Frame and sprite **quality** use a unified **1–100** scale (default 85). MJPEG/WebP mapping is shared across `CaptureFrame`, `Screenshot`, and `SpriteSheet`.
- `CaptureFrameFile` publishes outputs with explicit mode **0644**.
- Sprite sheets **pad** each tile to the configured width/height; hardware decode **filter chains** match `VideoDecoderArgs` per backend (VAAPI/D3D12, Vulkan, VideoToolbox, CUDA).
- HLS VOD bounded jobs stop on the **segment boundary** (no `-t` guard); restarts no longer unlink **ready** cached segments or treat `StopIndex` as a partial encode head under explicit-copy mode.

### Migration

- Prefer `CaptureFrame` / `CaptureFrameFile` with `FrameOptions` instead of `Screenshot` / `VideoPreview`. See [docs/capture.md](docs/capture.md).
