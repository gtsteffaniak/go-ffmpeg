package ops

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gtsteffaniak/go-ffmpeg/capabilities"
	ffexec "github.com/gtsteffaniak/go-ffmpeg/exec"
	"github.com/gtsteffaniak/go-ffmpeg/probe"
)

// DownloadHLSOptions archives a complete HLS VOD stream to a single file:
// it resolves master→variant→chunklist playlists, downloads every media
// segment (bounded concurrency + retries), then joins them (stream-copy
// when segments match, re-encode otherwise — see ConcatMedia).
//
// Live/event playlists (no #EXT-X-ENDLIST) are rejected: use
// StartHLSContinuous for those instead.
type DownloadHLSOptions struct {
	// PlaylistURL is the master or media playlist URL (.m3u8).
	PlaylistURL string
	// OutputPath is the joined output file (extension selects the container,
	// e.g. .m4a, .mp4, .mp3). Overwritten if present.
	OutputPath string
	// WorkDir holds downloaded segments. Empty = temp dir beside OutputPath,
	// removed after a successful join (kept on failure for inspection/resume).
	WorkDir string
	// KeepSegments keeps the downloaded segments after a successful join.
	KeepSegments bool
	// Concurrency bounds parallel segment downloads (0 = 8).
	Concurrency int
	// MaxRetries per segment (0 = 3). Retries use backoff (200ms × attempt).
	MaxRetries int
	// VariantBandwidth selects a variant from a master playlist by closest
	// BANDWIDTH (0 = highest BANDWIDTH).
	VariantBandwidth int
	// Headers/UserAgent are sent on every playlist and segment request.
	UserAgent string
	Headers   map[string]string
	// Timeout bounds the whole operation (0 = no extra bound beyond ctx;
	// segment requests get 60s each).
	Timeout time.Duration
	// OnProgress, when set, is called after each segment completes.
	OnProgress func(done, total int)
	// HTTPClient overrides the default client (tests).
	HTTPClient *http.Client
	// ExtraConcat may force the join strategy via ConcatMediaOptions fields
	// (Width/Height/FPS). Zero = pure copy-preferred join.
	ExtraConcat ConcatMediaOptions
}

// DownloadHLSResult reports what was fetched and written.
type DownloadHLSResult struct {
	OutputPath      string
	Segments        int
	VariantURL      string  // resolved media playlist URL actually downloaded
	TotalDuration   float64 // summed #EXTINF seconds
	Concat          ConcatPlan
	WorkDir         string // segment dir (set only when KeepSegments or on failure)
	BytesDownloaded int64
}

// hlsVariant is one #EXT-X-STREAM-INF entry.
type hlsVariant struct {
	URI       string
	Bandwidth int
	Codecs    string
}

// hlsMediaSegment is one #EXTINF + URI pair.
type hlsMediaSegment struct {
	URI    string
	DurSec float64
	Bytes  int64 // filled after download (or existing size on resume)
}

// parseHLSMaster parses #EXT-X-STREAM-INF variant entries.
func parseHLSMaster(body string) []hlsVariant {
	var out []hlsVariant
	var pending *hlsVariant
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "#EXT-X-STREAM-INF:") {
			v := hlsVariant{}
			attrs := line[len("#EXT-X-STREAM-INF:"):]
			for _, kv := range splitHLSAttrs(attrs) {
				k, val, ok := strings.Cut(kv, "=")
				if !ok {
					continue
				}
				val = strings.Trim(strings.TrimSpace(val), `"`)
				switch strings.TrimSpace(k) {
				case "BANDWIDTH":
					v.Bandwidth, _ = strconv.Atoi(val)
				case "CODECS":
					v.Codecs = val
				}
			}
			pending = &v
			continue
		}
		if pending != nil && line != "" && !strings.HasPrefix(line, "#") {
			pending.URI = line
			out = append(out, *pending)
			pending = nil
		}
	}
	return out
}

// splitHLSAttrs splits comma-separated attributes respecting quoted strings.
func splitHLSAttrs(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range s {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case r == ',' && !inQuote:
			out = append(out, cur.String())
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// parseHLSMediaPlaylist parses a media playlist. ok=false when #EXT-X-ENDLIST
// is absent (live window — caller should reject for download).
func parseHLSMediaPlaylist(body string) (segs []hlsMediaSegment, hasEndlist bool, err error) {
	scanner := bufio.NewScanner(strings.NewReader(body))
	var pendingDur float64
	hasExtInf := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#EXTM3U") {
			continue
		}
		if line == "#EXT-X-ENDLIST" {
			hasEndlist = true
			continue
		}
		if strings.HasPrefix(line, "#EXTINF:") {
			raw := strings.TrimPrefix(line, "#EXTINF:")
			if i := strings.Index(raw, ","); i >= 0 {
				raw = raw[:i]
			}
			dur, perr := strconv.ParseFloat(strings.TrimSpace(raw), 64)
			if perr != nil || dur < 0 {
				return nil, hasEndlist, fmt.Errorf("download hls: invalid #EXTINF %q", raw)
			}
			pendingDur = dur
			hasExtInf = true
			continue
		}
		if strings.HasPrefix(line, "#") {
			if strings.HasPrefix(line, "#EXT-X-KEY:") {
				if strings.Contains(line, "METHOD=NONE") {
					continue
				}
				return nil, hasEndlist, fmt.Errorf("download hls: encrypted segments (%s) are not supported", line)
			}
			continue
		}
		if !hasExtInf {
			return nil, hasEndlist, fmt.Errorf("download hls: segment URI %q is missing a preceding #EXTINF", line)
		}
		segs = append(segs, hlsMediaSegment{URI: line, DurSec: pendingDur})
		pendingDur = 0
		hasExtInf = false
	}
	if serr := scanner.Err(); serr != nil {
		return nil, hasEndlist, serr
	}
	return segs, hasEndlist, nil
}

// resolveHLSURL resolves ref against base (playlist URL).
func resolveHLSURL(base, ref string) (string, error) {
	b, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	return b.ResolveReference(r).String(), nil
}

// pickHLSVariant chooses by bandwidth: exact/closest when want>0, else max.
func pickHLSVariant(variants []hlsVariant, wantBandwidth int) (hlsVariant, bool) {
	if len(variants) == 0 {
		return hlsVariant{}, false
	}
	best := variants[0]
	if wantBandwidth > 0 {
		bestDiff := -1
		for _, v := range variants {
			d := v.Bandwidth - wantBandwidth
			if d < 0 {
				d = -d
			}
			if bestDiff == -1 || d < bestDiff {
				bestDiff = d
				best = v
			}
		}
		return best, true
	}
	for _, v := range variants[1:] {
		if v.Bandwidth > best.Bandwidth {
			best = v
		}
	}
	return best, true
}

// segFileName maps a segment index/URI to a local file name.
func segFileName(idx int, uri string) string {
	base := uri
	if u, err := url.Parse(uri); err == nil && u.Path != "" {
		base = filepath.Base(u.Path)
	}
	ext := filepath.Ext(base)
	if ext == "" {
		ext = ".ts"
	}
	return fmt.Sprintf("seg-%05d%s", idx, ext)
}

func newHLSHTTPClient(userAgent string, headers map[string]string, override *http.Client) *httpClient {
	c := override
	if c == nil {
		c = &http.Client{Timeout: 60 * time.Second}
	}
	return &httpClient{client: c, userAgent: userAgent, headers: headers}
}

type httpClient struct {
	client    *http.Client
	userAgent string
	headers   map[string]string
}

func (h *httpClient) get(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if h.userAgent != "" {
		req.Header.Set("User-Agent", h.userAgent)
	}
	for k, v := range h.headers {
		req.Header.Set(k, v)
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("GET %s: status %d: %s", rawURL, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return io.ReadAll(resp.Body)
}

// DownloadHLSRequirements gates DownloadHLS (see ops/download_hls.go
// registration). Defined here alongside the implementation.
func DownloadHLSRequirements() RequirementSet {
	return RequirementSet{
		MinProfile: capabilities.BuildFull,
		Protocols:  []string{"file", "http", "https", "tcp"},
	}
}

// ValidateDownloadHLSOptions rejects unusable/download-unsafe settings.
func ValidateDownloadHLSOptions(opts DownloadHLSOptions) error {
	if err := probe.ValidateHTTPHeaders(opts.UserAgent, opts.Headers); err != nil {
		return err
	}
	if opts.PlaylistURL == "" {
		return fmt.Errorf("download hls: PlaylistURL is required")
	}
	u, err := url.Parse(opts.PlaylistURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("download hls: PlaylistURL must be an http(s) URL")
	}
	if opts.OutputPath == "" {
		return fmt.Errorf("download hls: OutputPath is required")
	}
	if opts.Concurrency < 0 || opts.Concurrency > 64 {
		return fmt.Errorf("download hls: Concurrency out of range (0=default, max 64)")
	}
	if opts.MaxRetries < 0 || opts.MaxRetries > 10 {
		return fmt.Errorf("download hls: MaxRetries out of range (0=default, max 10)")
	}
	if opts.VariantBandwidth < 0 {
		return fmt.Errorf("download hls: VariantBandwidth must not be negative")
	}
	return nil
}

// DownloadHLS archives a complete HLS VOD playlist to OutputPath.
func DownloadHLS(ctx context.Context, runner *ffexec.Runner, caps *capabilities.Capabilities, opts DownloadHLSOptions) (DownloadHLSResult, error) {
	if err := ValidateDownloadHLSOptions(opts); err != nil {
		return DownloadHLSResult{}, err
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}
	concurrency := opts.Concurrency
	if concurrency == 0 {
		concurrency = 8
	}
	maxRetries := opts.MaxRetries
	if maxRetries == 0 {
		maxRetries = 3
	}
	hc := newHLSHTTPClient(opts.UserAgent, opts.Headers, opts.HTTPClient)

	// 1) Resolve variant (master) → media playlist.
	mediaURL := opts.PlaylistURL
	first, err := hc.get(ctx, opts.PlaylistURL)
	if err != nil {
		return DownloadHLSResult{}, fmt.Errorf("download hls: fetch playlist: %w", err)
	}
	body := string(first)
	if variants := parseHLSMaster(body); len(variants) > 0 {
		picked, ok := pickHLSVariant(variants, opts.VariantBandwidth)
		if !ok {
			return DownloadHLSResult{}, fmt.Errorf("download hls: no variants in master playlist")
		}
		resolved, rerr := resolveHLSURL(opts.PlaylistURL, picked.URI)
		if rerr != nil {
			return DownloadHLSResult{}, fmt.Errorf("download hls: resolve variant: %w", rerr)
		}
		mediaURL = resolved
		b, gerr := hc.get(ctx, mediaURL)
		if gerr != nil {
			return DownloadHLSResult{}, fmt.Errorf("download hls: fetch variant playlist: %w", gerr)
		}
		body = string(b)
	}
	segs, hasEndlist, perr := parseHLSMediaPlaylist(body)
	if perr != nil {
		return DownloadHLSResult{}, perr
	}
	if !hasEndlist {
		return DownloadHLSResult{}, fmt.Errorf("download hls: playlist has no #EXT-X-ENDLIST (live/event streams are not downloadable; use StartHLSContinuous)")
	}
	if len(segs) == 0 {
		return DownloadHLSResult{}, fmt.Errorf("download hls: playlist contains no segments")
	}
	var totalDur float64
	for _, s := range segs {
		totalDur += s.DurSec
	}

	// 2) Work dir (resume-friendly: existing non-empty segments are kept).
	workDir := opts.WorkDir
	ownedWorkDir := false
	if workDir == "" {
		absOut, _ := filepath.Abs(opts.OutputPath)
		parent := filepath.Dir(absOut)
		tmp, terr := os.MkdirTemp(parent, ".hlsdl-*")
		if terr != nil {
			return DownloadHLSResult{}, fmt.Errorf("download hls: create work dir: %w", terr)
		}
		workDir = tmp
		ownedWorkDir = true
	} else if merr := os.MkdirAll(workDir, 0o755); merr != nil {
		return DownloadHLSResult{}, fmt.Errorf("download hls: create work dir: %w", merr)
	}
	fail := func(err error) (DownloadHLSResult, error) {
		r := DownloadHLSResult{OutputPath: opts.OutputPath, Segments: len(segs), VariantURL: mediaURL, TotalDuration: totalDur, WorkDir: workDir}
		return r, err
	}

	// 3) Download segments with bounded concurrency + retries.
	type segJob struct {
		idx  int
		seg  hlsMediaSegment
		path string
		url  string
	}
	jobs := make(chan segJob)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	var downloadedBytes int64
	doneCount := 0
	worker := func() {
		defer wg.Done()
		for j := range jobs {
			if st, serr := os.Stat(j.path); serr == nil && st.Size() > 0 {
				mu.Lock()
				segs[j.idx].Bytes = st.Size()
				doneCount++
				d := doneCount
				mu.Unlock()
				if opts.OnProgress != nil {
					opts.OnProgress(d, len(segs))
				}
				continue
			}
			var lastErr error
			ok := false
			for attempt := 0; attempt <= maxRetries; attempt++ {
				if attempt > 0 {
					select {
					case <-ctx.Done():
						lastErr = ctx.Err()
					case <-time.After(time.Duration(attempt) * 200 * time.Millisecond):
					}
					if ctx.Err() != nil {
						break
					}
				}
				data, gerr := hc.get(ctx, j.url)
				if gerr != nil {
					lastErr = gerr
					continue
				}
				if werr := os.WriteFile(j.path, data, 0o644); werr != nil {
					lastErr = werr
					continue
				}
				mu.Lock()
				segs[j.idx].Bytes = int64(len(data))
				downloadedBytes += int64(len(data))
				doneCount++
				d := doneCount
				mu.Unlock()
				if opts.OnProgress != nil {
					opts.OnProgress(d, len(segs))
				}
				ok = true
				break
			}
			if !ok {
				mu.Lock()
				if firstErr == nil {
					firstErr = fmt.Errorf("download hls: segment %d (%s): %w", j.idx, j.url, lastErr)
				}
				mu.Unlock()
			}
		}
	}
	nw := concurrency
	if nw > len(segs) {
		nw = len(segs)
	}
	wg.Add(nw)
	for i := 0; i < nw; i++ {
		go worker()
	}
	paths := make([]string, len(segs))
	for i, s := range segs {
		resolved, rerr := resolveHLSURL(mediaURL, s.URI)
		if rerr != nil {
			close(jobs)
			wg.Wait()
			return fail(fmt.Errorf("download hls: resolve segment %d: %w", i, rerr))
		}
		p := filepath.Join(workDir, segFileName(i, s.URI))
		paths[i] = p
		jobs <- segJob{idx: i, seg: s, path: p, url: resolved}
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return fail(firstErr)
	}
	// Existing (resumed) bytes count toward the report but not "downloaded".
	for _, s := range segs {
		_ = s
	}

	// 4) Join. MPEG-TS segments from one encoder are a single contiguous
	// stream: binary concatenation + one remux preserves sample-accurate
	// timestamps, whereas the concat demuxer loses ~50ms at every join
	// (~10s over 185 segments measured; ffmpeg's native HLS demuxer loses
	// the same amount). Non-TS segments (fMP4 etc.) must use ConcatMedia.
	concatOpts := opts.ExtraConcat
	concatOpts.Inputs = paths
	concatOpts.OutputPath = opts.OutputPath
	forceDemuxer := concatOpts.Width > 0 || concatOpts.FPS > 0
	plan, cerr := joinDownloadedSegments(ctx, runner, caps, concatOpts, paths, workDir, forceDemuxer)
	if cerr != nil {
		return fail(fmt.Errorf("download hls: concat: %w", cerr))
	}
	res := DownloadHLSResult{
		OutputPath: opts.OutputPath, Segments: len(segs), VariantURL: mediaURL,
		TotalDuration: totalDur, Concat: plan, BytesDownloaded: downloadedBytes,
	}
	sort.Slice(paths, func(a, b int) bool { return paths[a] < paths[b] }) // ordered already; keep deterministic
	if opts.KeepSegments || !ownedWorkDir {
		res.WorkDir = workDir
	} else {
		_ = os.RemoveAll(workDir) // success + owned temp: clean up
	}
	return res, nil
}

// joinDownloadedSegments joins downloaded HLS segments. When every segment
// is MPEG-TS and no rescale/rate change was requested, segments are binary-
// concatenated and remuxed once (lossless timestamps); otherwise it falls
// back to ConcatMedia (concat demuxer). ExtraConcat.OnPlan still fires via
// ConcatMedia on the fallback path.
func joinDownloadedSegments(ctx context.Context, runner *ffexec.Runner, caps *capabilities.Capabilities, concatOpts ConcatMediaOptions, paths []string, workDir string, forceDemuxer bool) (ConcatPlan, error) {
	if !forceDemuxer && allTSSegments(paths) && len(paths) > 0 {
		joined := filepath.Join(workDir, "_joined.ts")
		if werr := writeConcatenated(joined, paths); werr != nil {
			return ConcatPlan{}, werr
		}
		defer os.Remove(joined)
		// Single remux of the contiguous stream. Map audio explicitly and
		// video when present; bare -map 0 fails on TS timed_id3 data
		// streams (unsupported in MP4/M4A containers).
		args := []string{"-hide_banner", "-nostats"}
		args = runner.AppendProtocolWhitelistArgs(args)
		args = append(args, "-i", joined, "-map", "0:a", "-map", "0:v?", "-c", "copy", "-y", concatOpts.OutputPath)
		if _, rerr := runner.RunFFmpeg(ctx, args...); rerr != nil {
			// Fall through to the demuxer path rather than failing the
			// whole download for a join quirk.
			return ConcatMedia(ctx, runner, caps, concatOpts)
		}
		return ConcatPlan{Action: ConcatActionCopy, Reason: "binary-concatenated contiguous TS segments, single remux (lossless joins)", Inputs: len(paths), Probed: true}, nil
	}
	return ConcatMedia(ctx, runner, caps, concatOpts)
}

func allTSSegments(paths []string) bool {
	for _, p := range paths {
		ext := strings.ToLower(filepath.Ext(p))
		if ext != ".ts" && ext != ".mts" && ext != ".m2ts" {
			return false
		}
	}
	return len(paths) > 0
}

func writeConcatenated(dst string, srcs []string) error {
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	for _, src := range srcs {
		f, oerr := os.Open(src)
		if oerr != nil {
			out.Close()
			return oerr
		}
		_, cerr := io.Copy(out, f)
		f.Close()
		if cerr != nil {
			out.Close()
			return cerr
		}
	}
	return out.Close()
}
