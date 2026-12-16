# Working in go-ffmpeg

This guide applies to the entire repository. Start with the public `ffmpeg.Service` method and the closest test. Follow the call into the relevant package below. See [CONTRIBUTING.md](CONTRIBUTING.md) for setup, compatibility and release conventions.

## Keep the libraries independent

- **go-ffmpeg** owns typed FFmpeg and FFprobe tasks, command construction, capability detection, hardware fallback, process limits and output contracts. Keep Go logic that supports those tasks here, including HLS planning, timestamp handling and fMP4 inspection.
- **go-media** owns reusable native media operations such as container parsing, keyframe lookup, image decoding and metadata extraction. Keep go-ffmpeg independent of go-media and application packages.
- **The caller** chooses the backend, applies user settings, caches application results and runs shadow comparisons. Keep those decisions outside this library.

Reuse existing typed inputs before adding new ones. For example, a caller that knows the duration can supply `FrameOptions.DurationSec` for a percentage seek and skip a probe. Preserve the existing path when a hint is absent. Document units, valid ranges and precedence. Test both paths and count subprocesses when claiming a speedup.

## Locate the change

| Task | Entry points | What to verify |
| --- | --- | --- |
| Capture and previews | `service_capture.go`, `ops/capture_frame.go`, [capture guide](docs/capture.md) | First frame, seconds, percentage, fast vs exact seek, scale and output |
| Stream facts | `probe/stream.go`, `probe/` tests | Stream selection, missing fields, rational rates, time bases and nonzero start times |
| Hardware and encoding | `capabilities/`, `service_accel.go`, `encode/`, [hardware guide](docs/hardware.md) | Device availability, codec support, software fallback and version-specific flags |
| HLS | `ops/hls_params.go`, `ops/hls_vod*.go`, `ops/hls_continuous*.go`, `mp4/` | Copy, remux and transcode decisions, segment boundaries, seek restarts and cache identity |
| Process lifecycle | `exec/`, `concurrency/`, `service_process.go` | Cancellation, timeouts, early exits, cleanup and slot release |

For on-demand HLS, read the [VOD contract](docs/hls-vod-contract.md) first. Keep playlist positions distinct from container offsets and fragment timestamps. Test across a restart and inspect the emitted media. Bump `HLSCacheSchemaVersion` when a change invalidates cached output or fingerprints.

## Implement a change

1. Reproduce a bug with a focused test. For a new operation, define typed options in `ops/`, register its requirements in `ops/register.go`, and expose it through `Service`. Keep flag details inside the library.
2. Check requirements with `require` before spawning. Gate version-dependent flags with `capabilities.FeatureFlags` and check [supported versions](docs/ffmpeg-versions.md). Preserve the minimum version and existing zero-value behavior for compatible v1 changes.
3. Use the existing runner with context and discrete arguments. Preserve input/output flag ordering, protocol restrictions and timeouts. Never build shell commands. Follow the [execution rules](docs/security.md) for caller-supplied inputs.
4. Acquire the appropriate probe, decode or encode slot. Release the probe slot before capture. Keep continuous jobs accounted for through `Wait`. Cover cancellation and startup failure as well as success.
5. Preserve typed errors. Distinguish unsupported requirements from execution failures. Follow `wrapOp` and `OperationError` conventions for encode failures. Use the injected logger and return errors instead of panicking.
6. Document exported behavior with Go comments, an `Example` test and the [operation catalog](docs/operations.md). Add a runnable example under `examples/` for a new multi-step workflow.

## Verify and report

Use the Go version in `go.mod`. Put FFmpeg and FFprobe on PATH for media tests. Run focused tests first, then choose checks for the affected paths from the repository root.

| Scope | Command |
| --- | --- |
| Focused packages, for example | `go test ./ops ./probe -count=1` |
| Go changes | `make lint` and `make test` |
| Shared state or job lifecycle | `make test-race` |
| Real media behavior | `make test-integration` with the bundled sample |
| HLS behavior | `make test-hls` for the separate `test/hls` module |
| Cross-version behavior | `make test-ffmpeg-matrix` with Docker |

For documentation-only changes, verify referenced paths and commands and run `git diff --check`. For code changes, format touched Go files with `gofmt -s -w`. Keep generated fixtures, report media and local module overrides out of commits.

In the PR, summarize observable behavior and compatibility, list checks run and disclose gaps. For media changes include the FFmpeg version, hardware or software path, and evidence from the output such as dimensions, timestamps or playable segments.
