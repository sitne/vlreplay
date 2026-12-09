package vod

import (
	"context"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPreviewFrameQuantization(t *testing.T) {
	cases := []struct {
		sec  float64
		want int64
	}{
		{0, 0},
		{0.1, 0},
		{-2, 0},
		{math.NaN(), 0},
		{0.13, 250},
		{0.24, 250},
		{0.38, 500},
		{1.0, 1000},
		{1.12, 1000},
		{1.13, 1250},
		{15.0, 15000},
	}
	for _, tc := range cases {
		if got := PreviewFrameMs(tc.sec); got != tc.want {
			t.Errorf("PreviewFrameMs(%v) = %d, want %d", tc.sec, got, tc.want)
		}
	}
}

func TestPreviewDecoderCoalescesLatestRequest(t *testing.T) {
	var (
		mu        sync.Mutex
		seen      []float64
		active    int
		maxActive int
	)
	gate := make(chan struct{})
	dec := &PreviewDecoder{
		Source: "mock",
		DecodeFrame: func(ctx context.Context, source string, sec float64) (*image.RGBA, error) {
			mu.Lock()
			active++
			if active > maxActive {
				maxActive = active
			}
			seen = append(seen, sec)
			mu.Unlock()
			<-gate
			mu.Lock()
			active--
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, 4, 4)), nil
		},
	}
	defer dec.Close()

	if _, ok := dec.FrameAt(1.0); ok {
		t.Fatal("the first request reported a cached frame")
	}
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) >= 1
	})
	dec.FrameAt(2.0)
	dec.FrameAt(3.0)
	close(gate)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(seen) >= 2
	})
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	got := append([]float64(nil), seen...)
	maxSeen := maxActive
	mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("decoded timestamps = %v, want exactly two decodes", got)
	}
	if got[0] != 1.0 || got[1] != 3.0 {
		t.Errorf("decoded timestamps = %v, want [1 3]", got)
	}
	if maxSeen != 1 {
		t.Errorf("max concurrent decodes = %d, want 1", maxSeen)
	}
}

func TestPreviewDecoderCacheHitQuantized(t *testing.T) {
	var (
		mu    sync.Mutex
		calls int
		secs  []float64
	)
	dec := &PreviewDecoder{
		Source: "mock",
		DecodeFrame: func(ctx context.Context, source string, sec float64) (*image.RGBA, error) {
			mu.Lock()
			calls++
			secs = append(secs, sec)
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, 8, 8)), nil
		},
	}
	defer dec.Close()

	if _, ok := dec.FrameAt(1.02); ok {
		t.Fatal("the fresh decoder reported a cached frame")
	}
	var first *image.RGBA
	waitFor(t, func() bool {
		img, ok := dec.FrameAt(1.08)
		if ok {
			first = img
		}
		return ok
	})
	second, ok := dec.FrameAt(1.10)
	if !ok || second != first {
		t.Fatalf("the same quantum did not hit the cache: ok=%v same=%v", ok, second == first)
	}
	mu.Lock()
	gotCalls := calls
	gotSecs := append([]float64(nil), secs...)
	mu.Unlock()
	if gotCalls != 1 {
		t.Errorf("DecodeFrame calls = %d, want 1", gotCalls)
	}
	if len(gotSecs) != 1 || gotSecs[0] != 1.0 {
		t.Errorf("DecodeFrame timestamps = %v, want [1]", gotSecs)
	}
}

func TestPreviewDecoderCloseStopsWorker(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	dec := &PreviewDecoder{
		Source: "mock",
		DecodeFrame: func(ctx context.Context, source string, sec float64) (*image.RGBA, error) {
			once.Do(func() { close(started) })
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	dec.FrameAt(0.5)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the decoder worker did not start")
	}
	done := make(chan struct{})
	go func() {
		dec.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not stop the decoding goroutine")
	}
	if _, ok := dec.FrameAt(1.0); ok {
		t.Fatal("FrameAt returned a frame after Close")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the decoder")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPreviewDecoderResolvesPageURLOnce(t *testing.T) {
	const resolved = "https://cdn.example/videoplayback?x=1"
	var (
		mu    sync.Mutex
		calls int
		srcs  []string
	)
	dec := &PreviewDecoder{
		Source: "https://www.youtube.com/watch?v=abc123",
		ResolveStream: func(context.Context, string) (string, error) {
			mu.Lock()
			calls++
			mu.Unlock()
			return resolved, nil
		},
		DecodeFrame: func(_ context.Context, source string, _ float64) (*image.RGBA, error) {
			mu.Lock()
			srcs = append(srcs, source)
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, 4, 4)), nil
		},
	}
	defer dec.Close()

	dec.FrameAt(0)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(srcs) >= 1
	})
	dec.FrameAt(1.0)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(srcs) >= 2
	})

	mu.Lock()
	gotCalls := calls
	gotSrcs := append([]string(nil), srcs...)
	mu.Unlock()
	if gotCalls != 1 {
		t.Errorf("ResolveStream calls = %d, want 1 (the resolution is cached)", gotCalls)
	}
	for _, source := range gotSrcs {
		if source != resolved {
			t.Errorf("decoded source = %q, want the resolved stream %q", source, resolved)
		}
	}
}

func TestPreviewDecoderNeverResolvesLocalFiles(t *testing.T) {
	local := filepath.Join(t.TempDir(), "clip.mp4")
	if err := os.WriteFile(local, []byte("not a real video"), 0o644); err != nil {
		t.Fatal(err)
	}
	var (
		mu  sync.Mutex
		got string
	)
	dec := &PreviewDecoder{
		Source: local,
		ResolveStream: func(context.Context, string) (string, error) {
			t.Error("ResolveStream was called for a local file path")
			return "", errors.New("must not resolve")
		},
		DecodeFrame: func(_ context.Context, source string, _ float64) (*image.RGBA, error) {
			mu.Lock()
			got = source
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, 4, 4)), nil
		},
	}
	defer dec.Close()

	dec.FrameAt(0)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return got != ""
	})
	mu.Lock()
	defer mu.Unlock()
	if got != local {
		t.Errorf("decoded source = %q, want the local path %q", got, local)
	}
}

func TestPreviewDecoderKeepsDirectMediaURL(t *testing.T) {
	const direct = "https://cdn.example/map.mp4?token=a"
	var (
		mu  sync.Mutex
		got string
	)
	dec := &PreviewDecoder{
		Source: direct,
		ResolveStream: func(context.Context, string) (string, error) {
			t.Error("ResolveStream was called for a direct media URL")
			return "", errors.New("must not resolve")
		},
		DecodeFrame: func(_ context.Context, source string, _ float64) (*image.RGBA, error) {
			mu.Lock()
			got = source
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, 4, 4)), nil
		},
	}
	defer dec.Close()

	dec.FrameAt(0)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return got != ""
	})
	if got != direct {
		t.Errorf("decoded source = %q, want the direct URL %q", got, direct)
	}
}

func TestPreviewDecoderResolveFailureIsReported(t *testing.T) {
	decodeCalls := 0
	dec := &PreviewDecoder{
		Source: "https://youtu.be/abc123",
		ResolveStream: func(context.Context, string) (string, error) {
			return "", errors.New("yt-dlp exploded")
		},
		DecodeFrame: func(context.Context, string, float64) (*image.RGBA, error) {
			decodeCalls++
			return image.NewRGBA(image.Rect(0, 0, 4, 4)), nil
		},
	}
	defer dec.Close()

	dec.FrameAt(0)
	waitFor(t, func() bool { return dec.Err() != nil })
	if err := dec.Err(); !strings.Contains(err.Error(), "resolve stream URL") ||
		!strings.Contains(err.Error(), "yt-dlp exploded") {
		t.Errorf("Err() = %v, want a clear stream-resolution failure", err)
	}
	if decodeCalls != 0 {
		t.Errorf("DecodeFrame ran %d times despite the resolution failure", decodeCalls)
	}
}

func TestPreviewDecoderStreamResolutionTTL(t *testing.T) {
	old := previewStreamTTL
	previewStreamTTL = time.Nanosecond
	t.Cleanup(func() { previewStreamTTL = old })

	var (
		mu      sync.Mutex
		calls   int
		decodes int
	)
	dec := &PreviewDecoder{
		Source: "https://www.youtube.com/watch?v=ttl",
		ResolveStream: func(context.Context, string) (string, error) {
			mu.Lock()
			calls++
			mu.Unlock()
			return "https://cdn.example/stream.mp4", nil
		},
		DecodeFrame: func(context.Context, string, float64) (*image.RGBA, error) {
			mu.Lock()
			decodes++
			mu.Unlock()
			return image.NewRGBA(image.Rect(0, 0, 4, 4)), nil
		},
	}
	defer dec.Close()

	dec.FrameAt(0)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return decodes >= 1
	})
	time.Sleep(time.Millisecond)
	dec.FrameAt(1.0)
	waitFor(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return decodes >= 2
	})
	mu.Lock()
	defer mu.Unlock()
	if calls != 2 {
		t.Errorf("ResolveStream calls = %d after the TTL expired, want 2", calls)
	}
}

func TestNeedsPreviewStreamResolve(t *testing.T) {
	cases := map[string]bool{
		"":                                        false,
		"clip.mp4":                                false,
		`C:\videos\clip.mp4`:                      false,
		"https://youtu.be/abc123":                 true,
		"https://www.youtube.com/watch?v=abc123":  true,
		"https://cdn.example/map.mp4?token=a":     false,
		"https://cdn.example/live.m3u8?token=a":   false,
		"https://cdn.example/hls/index.M3U8":      false,
		"https://cdn.example/manifest.mpd":        false,
		"https://cdn.example/videoplayback?x=abc": true,
	}
	for source, want := range cases {
		if got := needsPreviewStreamResolve(source); got != want {
			t.Errorf("needsPreviewStreamResolve(%q) = %v, want %v", source, got, want)
		}
	}
}

func TestResolveStreamURLBuildsYTDLPArgs(t *testing.T) {
	oldLook, oldRun := lookPreviewYTDLP, runPreviewYTDLP
	t.Cleanup(func() {
		lookPreviewYTDLP, runPreviewYTDLP = oldLook, oldRun
	})
	lookPreviewYTDLP = func() (string, error) { return "fake-yt-dlp", nil }
	var gotExe string
	var gotArgs []string
	runPreviewYTDLP = func(_ context.Context, exe string, args []string) (string, string, error) {
		gotExe = exe
		gotArgs = append([]string(nil), args...)
		return `{"url":"https://cdn.example/one.mp4","http_headers":{"User-Agent":"test"}}`, "", nil
	}

	out, err := ResolveStreamURL(context.Background(), "", "https://www.youtube.com/watch?v=args")
	if err != nil {
		t.Fatalf("ResolveStreamURL: %v", err)
	}
	if out != "https://cdn.example/one.mp4" {
		t.Errorf("output = %q, want the yt-dlp URL", out)
	}
	if gotExe != "fake-yt-dlp" {
		t.Errorf("exe = %q, want the discovered yt-dlp", gotExe)
	}
	if len(gotArgs) < 2 || gotArgs[len(gotArgs)-1] != "https://www.youtube.com/watch?v=args" ||
		gotArgs[len(gotArgs)-2] != "--" {
		t.Errorf("yt-dlp args = %v, want the URL last behind --", gotArgs)
	}
	if !hasPreviewArg(gotArgs, "--dump-single-json") || !hasPreviewArg(gotArgs, "--no-playlist") {
		t.Errorf("yt-dlp args = %v, want --dump-single-json and --no-playlist", gotArgs)
	}
	for i := range gotArgs {
		if gotArgs[i] == "-f" && (i+1 >= len(gotArgs) || gotArgs[i+1] != previewResolveFormat) {
			t.Errorf("yt-dlp -f = %v, want %q", gotArgs, previewResolveFormat)
		}
	}
}

func TestResolveStreamSpecKeepsHTTPHeaders(t *testing.T) {
	oldLook, oldRun := lookPreviewYTDLP, runPreviewYTDLP
	t.Cleanup(func() {
		lookPreviewYTDLP, runPreviewYTDLP = oldLook, oldRun
	})
	lookPreviewYTDLP = func() (string, error) { return "fake-yt-dlp", nil }
	runPreviewYTDLP = func(context.Context, string, []string) (string, string, error) {
		return `{
			"url": "https://rr1.googlevideo.com/videoplayback?x=1",
			"http_headers": {"User-Agent": "Mozilla/5.0", "Referer": "https://www.youtube.com/"}
		}`, "", nil
	}

	spec, err := ResolveStreamSpec(context.Background(), "", "https://youtu.be/abc")
	if err != nil {
		t.Fatalf("ResolveStreamSpec: %v", err)
	}
	if spec.URL != "https://rr1.googlevideo.com/videoplayback?x=1" {
		t.Errorf("URL = %q", spec.URL)
	}
	if spec.Headers["User-Agent"] != "Mozilla/5.0" || spec.Headers["Referer"] != "https://www.youtube.com/" {
		t.Errorf("headers = %v, want the yt-dlp http_headers", spec.Headers)
	}
}

func TestParsePreviewStreamSpecFallsBackToRequestedDownloads(t *testing.T) {
	spec, err := parsePreviewStreamSpec(`{
		"url": "",
		"requested_downloads": [{"url": "https://cdn.example/fallback.mp4", "http_headers": {"User-Agent": "ua"}}]
	}`)
	if err != nil {
		t.Fatalf("parsePreviewStreamSpec: %v", err)
	}
	if spec.URL != "https://cdn.example/fallback.mp4" || spec.Headers["User-Agent"] != "ua" {
		t.Errorf("spec = %+v, want the requested_downloads entry", spec)
	}
	if _, err := parsePreviewStreamSpec(`{"url":""}`); err == nil {
		t.Error("parsePreviewStreamSpec accepted empty metadata")
	}
	if _, err := parsePreviewStreamSpec(`not json`); err == nil {
		t.Error("parsePreviewStreamSpec accepted invalid JSON")
	}
}

func TestPreviewHeaderBlockIsSortedAndSanitized(t *testing.T) {
	got := previewHeaderBlock(map[string]string{
		"User-Agent": "Mozilla/5.0\r\nX-Injected: yes",
		"Referer":    "https://www.youtube.com/\n",
		"X-B":        "2",
		"X-A":        "1",
		"Bad\r\nKey": "dropped",
	})
	want := "Referer: https://www.youtube.com/\r\n" +
		"User-Agent: Mozilla/5.0X-Injected: yes\r\n" +
		"X-A: 1\r\n" +
		"X-B: 2\r\n"
	if got != want {
		t.Errorf("previewHeaderBlock =\n%q\nwant\n%q", got, want)
	}
	if block := previewHeaderBlock(nil); block != "" {
		t.Errorf("empty headers = %q, want empty", block)
	}
}

func TestIsPreviewPageURL(t *testing.T) {
	cases := map[string]bool{
		"https://www.youtube.com/watch?v=abc":           true,
		"https://youtu.be/abc":                          true,
		"https://www.twitch.tv/videos/123":              true,
		"https://clips.twitch.tv/abc":                   true,
		"https://rr1.googlevideo.com/videoplayback?x=1": false,
		"https://cdn.example/map.mp4":                   false,
		`C:\videos\clip.mp4`:                            false,
		"":                                              false,
	}
	for raw, want := range cases {
		if got := isPreviewPageURL(raw); got != want {
			t.Errorf("isPreviewPageURL(%q) = %v, want %v", raw, got, want)
		}
	}
}

func hasPreviewArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func TestBuildPreviewProxySkipsExistingOutput(t *testing.T) {
	oldRun := runPreviewFFmpeg
	t.Cleanup(func() { runPreviewFFmpeg = oldRun })
	runPreviewFFmpeg = func(context.Context, string, []string) (string, error) {
		t.Error("ffmpeg ran for an existing non-empty proxy")
		return "", nil
	}
	out := filepath.Join(t.TempDir(), "vod_previews", "key.mp4")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(out, []byte("already built"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := BuildPreviewProxy(context.Background(), "ffmpeg", "input.mp4", out, 5, 10); err != nil {
		t.Fatalf("BuildPreviewProxy on an existing proxy = %v, want nil", err)
	}
}

func TestBuildPreviewProxyWritesAtomically(t *testing.T) {
	oldRun := runPreviewFFmpeg
	t.Cleanup(func() { runPreviewFFmpeg = oldRun })
	var gotExe string
	var gotArgs []string
	runPreviewFFmpeg = func(_ context.Context, exe string, args []string) (string, error) {
		gotExe = exe
		gotArgs = append([]string(nil), args...)
		if err := os.WriteFile(args[len(args)-1], []byte("proxy bytes"), 0o644); err != nil {
			return "", err
		}
		return "", nil
	}
	out := filepath.Join(t.TempDir(), "vod_previews", "key.mp4")
	if err := BuildPreviewProxy(context.Background(), "ffmpeg-custom", "input.mp4", out, 12.5, 30); err != nil {
		t.Fatalf("BuildPreviewProxy: %v", err)
	}
	raw, err := os.ReadFile(out)
	if err != nil || string(raw) != "proxy bytes" {
		t.Fatalf("output = %q, err = %v, want the renamed temporary file", raw, err)
	}
	if _, err := os.Stat(out + ".tmp.mp4"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("temporary file was left behind: %v", err)
	}
	if gotExe != "ffmpeg-custom" {
		t.Errorf("exe = %q, want the given ffmpeg", gotExe)
	}
	ss := indexOfPreviewArg(gotArgs, "-ss")
	in := indexOfPreviewArg(gotArgs, "-i")
	dur := indexOfPreviewArg(gotArgs, "-t")
	if ss < 0 || in < 0 || dur < 0 || !(ss < in && in < dur) {
		t.Fatalf("ffmpeg args = %v, want -ss before -i and -t after it", gotArgs)
	}
	if gotArgs[ss+1] != "12.500" || gotArgs[dur+1] != "30.000" {
		t.Errorf("ffmpeg seek/duration = %q/%q, want 12.500/30.000", gotArgs[ss+1], gotArgs[dur+1])
	}
	for _, want := range []string{"-an", "scale=480:-2", "libx264", "ultrafast", "30", "+faststart"} {
		if !hasPreviewArg(gotArgs, want) {
			t.Errorf("ffmpeg args = %v, missing %q", gotArgs, want)
		}
	}
}

func TestBuildPreviewProxyCleansTempOnFailure(t *testing.T) {
	oldRun := runPreviewFFmpeg
	t.Cleanup(func() { runPreviewFFmpeg = oldRun })
	runPreviewFFmpeg = func(context.Context, string, []string) (string, error) {
		return "ffmpeg exploded", errors.New("exit status 1")
	}
	out := filepath.Join(t.TempDir(), "vod_previews", "key.mp4")
	err := BuildPreviewProxy(context.Background(), "ffmpeg", "input.mp4", out, 0, 0)
	if err == nil || !strings.Contains(err.Error(), "ffmpeg exploded") {
		t.Fatalf("BuildPreviewProxy error = %v, want the ffmpeg stderr", err)
	}
	for _, file := range []string{out, out + ".tmp.mp4"} {
		if _, statErr := os.Stat(file); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("%s was left behind: %v", file, statErr)
		}
	}
}

func TestBuildPreviewProxyFromURLPassesHeadersBeforeInput(t *testing.T) {
	oldLook, oldYT, oldFF := lookPreviewYTDLP, runPreviewYTDLP, runPreviewFFmpeg
	t.Cleanup(func() {
		lookPreviewYTDLP, runPreviewYTDLP, runPreviewFFmpeg = oldLook, oldYT, oldFF
	})
	lookPreviewYTDLP = func() (string, error) { return "fake-yt-dlp", nil }
	var ytArgs []string
	runPreviewYTDLP = func(_ context.Context, _ string, args []string) (string, string, error) {
		ytArgs = append([]string(nil), args...)
		return `{
			"url": "https://rr1.googlevideo.com/videoplayback?x=1",
			"http_headers": {"User-Agent": "Mozilla/5.0", "Referer": "https://www.youtube.com/"}
		}`, "", nil
	}
	var ffArgs []string
	runPreviewFFmpeg = func(_ context.Context, _ string, args []string) (string, error) {
		ffArgs = append([]string(nil), args...)
		if err := os.WriteFile(args[len(args)-1], []byte("proxy bytes"), 0o644); err != nil {
			return "", err
		}
		return "", nil
	}

	out := filepath.Join(t.TempDir(), "vod_previews", "key.mp4")
	if err := BuildPreviewProxyFromURL(context.Background(), "fake-yt-dlp", "ffmpeg",
		"https://www.youtube.com/watch?v=abc", out, 10, 30); err != nil {
		t.Fatalf("BuildPreviewProxyFromURL: %v", err)
	}
	if !hasPreviewArg(ytArgs, "--dump-single-json") {
		t.Errorf("yt-dlp args = %v, want --dump-single-json", ytArgs)
	}
	headers := indexOfPreviewArg(ffArgs, "-headers")
	input := indexOfPreviewArg(ffArgs, "-i")
	if headers < 0 || input != headers+2 {
		t.Fatalf("ffmpeg args = %v, want -headers immediately before -i", ffArgs)
	}
	wantHeaders := "Referer: https://www.youtube.com/\r\nUser-Agent: Mozilla/5.0\r\n"
	if ffArgs[headers+1] != wantHeaders {
		t.Errorf("ffmpeg headers = %q, want %q", ffArgs[headers+1], wantHeaders)
	}
	if ffArgs[input+1] != "https://rr1.googlevideo.com/videoplayback?x=1" {
		t.Errorf("ffmpeg input = %q, want the resolved stream", ffArgs[input+1])
	}
	if raw, err := os.ReadFile(out); err != nil || string(raw) != "proxy bytes" {
		t.Errorf("output = %q, err = %v", raw, err)
	}
}

func TestBuildPreviewProxyResolvesPageURL(t *testing.T) {
	oldLook, oldYT, oldFF := lookPreviewYTDLP, runPreviewYTDLP, runPreviewFFmpeg
	t.Cleanup(func() {
		lookPreviewYTDLP, runPreviewYTDLP, runPreviewFFmpeg = oldLook, oldYT, oldFF
	})
	lookPreviewYTDLP = func() (string, error) { return "fake-yt-dlp", nil }
	runPreviewYTDLP = func(context.Context, string, []string) (string, string, error) {
		return `{"url":"https://cdn.example/stream.mp4","http_headers":{"User-Agent":"ua"}}`, "", nil
	}
	var ffArgs []string
	runPreviewFFmpeg = func(_ context.Context, _ string, args []string) (string, error) {
		ffArgs = append([]string(nil), args...)
		return "", os.WriteFile(args[len(args)-1], []byte("proxy"), 0o644)
	}

	out := filepath.Join(t.TempDir(), "key.mp4")
	if err := BuildPreviewProxy(context.Background(), "ffmpeg", "https://youtu.be/abc", out, 0, 10); err != nil {
		t.Fatalf("BuildPreviewProxy: %v", err)
	}
	if input := indexOfPreviewArg(ffArgs, "-i"); input < 0 || ffArgs[input+1] != "https://cdn.example/stream.mp4" {
		t.Errorf("ffmpeg args = %v, want the resolved stream as input", ffArgs)
	}
	if !hasPreviewArg(ffArgs, "-headers") {
		t.Errorf("ffmpeg args = %v, want the resolved headers", ffArgs)
	}
}

func indexOfPreviewArg(args []string, want string) int {
	for i, arg := range args {
		if arg == want {
			return i
		}
	}
	return -1
}

func init() {
	previewStreamSettleDelay = 0
}

func TestManagedYTDLPPath(t *testing.T) {
	if got := ManagedYTDLPPath(""); got != "" {
		t.Fatalf("ManagedYTDLPPath empty = %q, want empty", got)
	}
	got := ManagedYTDLPPath("/tmp/vlreplay-data")
	if filepath.Base(filepath.Dir(got)) != "bin" {
		t.Fatalf("ManagedYTDLPPath dir = %q, want bin", got)
	}
}

func TestWaitPreviewStreamSettleHonorsContextCancel(t *testing.T) {
	orig := previewStreamSettleDelay
	previewStreamSettleDelay = 5 * time.Second
	t.Cleanup(func() { previewStreamSettleDelay = orig })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := waitPreviewStreamSettle(ctx, "https://youtu.be/abc", "https://rr1.googlevideo.com/videoplayback?x=1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if err := waitPreviewStreamSettle(context.Background(), "https://example.com/a", "https://cdn.example/v.mp4"); err != nil {
		t.Fatalf("non-youtube stream should not wait: %v", err)
	}
}
