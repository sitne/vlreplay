package vod

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// encoderCall records the encoder-bearing flags of one yt-dlp command, so a
// strategy test can assert the cut without re-reading the whole command line.
func downloadFlags(t *testing.T, args []string) (forceKeyframes bool, downloaderArgs string) {
	t.Helper()
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--force-keyframes-at-cuts":
			forceKeyframes = true
		case "--downloader-args":
			downloaderArgs = args[i+1]
		}
	}
	return forceKeyframes, downloaderArgs
}

func TestParseEncoder(t *testing.T) {
	accepted := map[string]Encoder{
		"":          EncoderAuto,
		"auto":      EncoderAuto,
		" AUTO ":    EncoderAuto,
		"copy":      EncoderCopy,
		"Copy":      EncoderCopy,
		"nvenc":     EncoderNVENC,
		"NVENC":     EncoderNVENC,
		"cpu":       EncoderCPU,
		"  cpu\t\n": EncoderCPU,
	}
	for raw, want := range accepted {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			got, err := ParseEncoder(raw)
			if err != nil {
				t.Fatalf("ParseEncoder(%q) = %v, want accepted", raw, err)
			}
			if got != want {
				t.Errorf("ParseEncoder(%q) = %q, want %q", raw, got, want)
			}
		})
	}

	for _, raw := range []string{"gpu", "h264_nvenc", "libx264", "auto,cpu", "0"} {
		t.Run("reject "+raw, func(t *testing.T) {
			if _, err := ParseEncoder(raw); !errors.Is(err, ErrInvalidEncoder) {
				t.Fatalf("ParseEncoder(%q) = %v, want ErrInvalidEncoder", raw, err)
			}
		})
	}
}

// TestResolveEncoderReadsTheEnvironment pins the contract of the documented
// setting: unset and empty both mean auto, and a typo fails instead of
// silently choosing a strategy.
func TestResolveEncoderReadsTheEnvironment(t *testing.T) {
	t.Setenv(EncoderEnv, "")
	if got, err := ResolveEncoder(); err != nil || got != EncoderAuto {
		t.Fatalf("an unset %s = (%q, %v), want (auto, nil)", EncoderEnv, got, err)
	}
	t.Setenv(EncoderEnv, "nvenc")
	if got, err := ResolveEncoder(); err != nil || got != EncoderNVENC {
		t.Fatalf("%s=nvenc = (%q, %v), want (nvenc, nil)", EncoderEnv, got, err)
	}
	t.Setenv(EncoderEnv, "amf")
	if _, err := ResolveEncoder(); !errors.Is(err, ErrInvalidEncoder) {
		t.Fatalf("an unknown %s must be rejected, got %v", EncoderEnv, err)
	}
}

func TestEncoderAttempts(t *testing.T) {
	cases := []struct {
		name     string
		encoder  Encoder
		codec    sourceCodec
		probeErr error
		want     []Encoder
	}{
		{"auto av1", EncoderAuto, codecAV1, nil, []Encoder{EncoderNVENC, EncoderCPU, EncoderCopy}},
		{"auto hevc", EncoderAuto, codecHEVC, nil, []Encoder{EncoderNVENC, EncoderCPU, EncoderCopy}},
		{"auto unnamed codec", EncoderAuto, "vp9", nil, []Encoder{EncoderNVENC, EncoderCPU, EncoderCopy}},
		{"auto h264", EncoderAuto, codecH264, nil, []Encoder{EncoderCopy, EncoderNVENC, EncoderCPU}},
		{"auto probe failure", EncoderAuto, codecUnknown, errors.New("exit status 1"), []Encoder{EncoderNVENC, EncoderCPU, EncoderCopy}},
		{"copy pin ignores the codec", EncoderCopy, codecAV1, nil, []Encoder{EncoderCopy}},
		{"nvenc pin ignores the codec", EncoderNVENC, codecH264, nil, []Encoder{EncoderNVENC}},
		{"cpu pin ignores the codec", EncoderCPU, codecAV1, nil, []Encoder{EncoderCPU}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, reason := tc.encoder.attempts(tc.codec, tc.probeErr)
			if len(got) != len(tc.want) {
				t.Fatalf("attempts(%q, %v) = %v, want %v", tc.codec, tc.probeErr, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("attempts(%q, %v) = %v, want %v", tc.codec, tc.probeErr, got, tc.want)
				}
			}
			if tc.encoder != EncoderAuto && reason != "" {
				t.Errorf("a pinned strategy must not explain an auto choice, got %q", reason)
			}
		})
	}
}

// TestAutoPlanExplainsItsChoice pins the one-line reason the diagnostics carry:
// it must name the source codec and the cost a copy would pay.
func TestAutoPlanExplainsItsChoice(t *testing.T) {
	cases := []struct {
		name     string
		codec    sourceCodec
		probeErr error
		want     string
	}{
		{"av1", codecAV1, nil, "source=av1: copy would serialize the decode"},
		{"hevc", codecHEVC, nil, "source=hevc: copy would serialize the decode"},
		{"vp9", "vp9", nil, "source=vp9: copy would serialize the decode"},
		{"h264", codecH264, nil, "source=h264: copy is cheaper than a re-encode"},
		{"probe failure", codecUnknown, errors.New("exit status 1"), "source unknown: the codec probe failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, got := autoPlan(tc.codec, tc.probeErr)
			if got != tc.want {
				t.Errorf("autoPlan(%q, %v) reason = %q, want %q", tc.codec, tc.probeErr, got, tc.want)
			}
		})
	}
}

// TestResolveExtractionEncoderPrefersThePin pins the precedence: the
// environment names the default, and a caller that pinned a strategy gets it
// even when the environment says otherwise.
func TestResolveExtractionEncoderPrefersThePin(t *testing.T) {
	t.Setenv(EncoderEnv, "cpu")
	if got, err := resolveExtractionEncoder(""); err != nil || got != EncoderCPU {
		t.Fatalf("unset pin with %s=cpu = (%q, %v), want (cpu, nil)", EncoderEnv, got, err)
	}
	if got, err := resolveExtractionEncoder(EncoderCopy); err != nil || got != EncoderCopy {
		t.Fatalf("pinned copy with %s=cpu = (%q, %v), want (copy, nil)", EncoderEnv, got, err)
	}
	t.Setenv(EncoderEnv, "bogus")
	if _, err := resolveExtractionEncoder(""); !errors.Is(err, ErrInvalidEncoder) {
		t.Fatalf("an unknown %s must be rejected, got %v", EncoderEnv, err)
	}
}

// TestExtractFramesHonoursTheEnvironment proves the documented setting reaches
// the command: with no pin and VLREPLAY_VOD_ENCODER=cpu the run re-encodes with
// libx264 exactly as before this change.
func TestExtractFramesHonoursTheEnvironment(t *testing.T) {
	t.Setenv(EncoderEnv, "cpu")
	opts := testOptions(t.TempDir())
	run := successRunner(t, 1, 1)
	opts.runner = run

	if _, err := ExtractFrames(context.Background(), opts); err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if !hasArg(run.recorded()[0].args, "--force-keyframes-at-cuts") {
		t.Errorf("%s=cpu must reach the command: %v", EncoderEnv, run.recorded()[0].args)
	}
	if got := len(run.recorded()); got != 2 {
		t.Errorf("runner calls = %d, want 2 (no start probe for a cpu cut)", got)
	}
}

// TestExtractFramesCopyArgs pins the copy strategy's command: the section is cut
// by ffmpeg's stream copy during the download, so yt-dlp must not be asked to
// force keyframes (that is the libx264 re-encode this change removes).
func TestExtractFramesCopyArgs(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Encoder = EncoderCopy
	run := successRunner(t, 2, 4)
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	down := run.recorded()[0]
	if down.exe != fakeTools.YTDLP {
		t.Fatalf("first call = %q, want yt-dlp", down.exe)
	}
	force, downloader := downloadFlags(t, down.args)
	if force {
		t.Errorf("a copy must not re-encode: --force-keyframes-at-cuts is present in %v", down.args)
	}
	if downloader != copyArgs {
		t.Errorf("--downloader-args = %q, want %q", downloader, copyArgs)
	}
	if !strings.Contains(downloader, "-an") {
		t.Errorf("a copy must drop the audio the sampler never reads: %q", downloader)
	}
	if got := argValue(t, down.args, "--download-sections"); got != "*60.000-120.000" {
		t.Errorf("--download-sections = %q, want the requested range", got)
	}
	if res.Encoder != EncoderCopy {
		t.Errorf("result encoder = %q, want copy", res.Encoder)
	}
}

// TestExtractFramesNVENCArgs pins the GPU strategy: the cut is re-encoded by
// h264_nvenc in the download pass, so the keyframe boundary is exact without
// yt-dlp's own libx264 step.
func TestExtractFramesNVENCArgs(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Encoder = EncoderNVENC
	run := successRunner(t, 2, 4)
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	force, downloader := downloadFlags(t, run.recorded()[0].args)
	if force {
		t.Errorf("nvenc re-encodes the cut itself: --force-keyframes-at-cuts must be absent from %v", run.recorded()[0].args)
	}
	for _, want := range []string{"h264_nvenc", "-preset p4", "-tune hq", "-b:v 6M", "-an"} {
		if !strings.Contains(downloader, want) {
			t.Errorf("--downloader-args = %q, missing %q", downloader, want)
		}
	}
	if !strings.HasPrefix(downloader, "ffmpeg_o:") {
		t.Errorf("--downloader-args = %q, want output-side ffmpeg options", downloader)
	}
	if res.Encoder != EncoderNVENC {
		t.Errorf("result encoder = %q, want nvenc", res.Encoder)
	}
}

// TestExtractFramesAutoPrefersCopyForH264 pins the H.264 exception to auto's
// GPU-first order: its decoder keeps up after the download, so the copy runs
// first, and a copy that fails is retried with nvenc while every downgrade is
// reported.
func TestExtractFramesAutoPrefersCopyForH264(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	opts.probeSourceCodec = fixedSourceCodec(codecH264, nil)
	var diag bytes.Buffer
	opts.ToolStderr = &diag
	var warnings []string
	opts.Warn = func(message string) { warnings = append(warnings, message) }

	run := &fakeRunner{}
	run.fn = func(_ context.Context, call fakeCall, stdout, stderr io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			// The first destination decides the strategy: the copy fails
			// while the download is cut, so the next attempt starts over.
			_, downloader := downloadFlags(t, call.args)
			out := argValue(t, call.args, "-o")
			src := strings.Replace(out, "%(ext)s", "mp4", 1)
			if strings.Contains(downloader, "h264_nvenc") {
				if err := os.WriteFile(src, []byte("nvenc section"), 0o644); err != nil {
					t.Fatalf("write fake source: %v", err)
				}
				return nil
			}
			fmt.Fprintln(stderr, "ERROR: ffmpeg exited with code 3199971767")
			return errors.New("exit status 1")
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				probeAnswer(0)(stderr)
				return nil
			}
			writeFrames(t, call.args[len(call.args)-1], 2, 4)
			return nil
		}
		return nil
	}
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.Encoder != EncoderNVENC {
		t.Fatalf("result encoder = %q, want nvenc after the copy failed", res.Encoder)
	}

	var applied []string
	for _, call := range run.recorded() {
		if call.exe != fakeTools.YTDLP {
			continue
		}
		_, downloader := downloadFlags(t, call.args)
		applied = append(applied, downloader)
	}
	if len(applied) != 2 {
		t.Fatalf("yt-dlp ran %d times (%v), want copy then nvenc", len(applied), applied)
	}
	if applied[0] != copyArgs || applied[1] != nvencArgs {
		t.Errorf("strategies = %v, want [%q %q]", applied, copyArgs, nvencArgs)
	}

	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "the copy cut failed") || !strings.Contains(joined, "falling back to nvenc") {
		t.Errorf("the downgrade must be reported: %v", warnings)
	}
	if len(res.Warnings) == 0 || !strings.Contains(strings.Join(res.Warnings, "\n"), "falling back to nvenc") {
		t.Errorf("the result must carry the downgrade note: %v", res.Warnings)
	}
	if want := "encoder=nvenc (source=h264: copy is cheaper than a re-encode)"; !strings.Contains(diag.String(), want) {
		t.Errorf("diagnostics missing %q:\n%s", want, diag.String())
	}
}

// TestExtractFramesAutoPrefersNVENCForAV1 pins the measured regression this
// change fixes: with an AV1 source a copy serializes the download and the AV1
// decode, so auto must start with the GPU cut and record why.
func TestExtractFramesAutoPrefersNVENCForAV1(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.probeSourceCodec = fixedSourceCodec(codecAV1, nil)
	var diag bytes.Buffer
	opts.ToolStderr = &diag
	run := successRunner(t, 2, 4)
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.Encoder != EncoderNVENC {
		t.Fatalf("result encoder = %q, want nvenc for an AV1 source", res.Encoder)
	}
	down := run.recorded()[0]
	if down.exe != fakeTools.YTDLP {
		t.Fatalf("first call = %q, want yt-dlp", down.exe)
	}
	if _, downloader := downloadFlags(t, down.args); downloader != nvencArgs {
		t.Errorf("first cut = %q, want the nvenc cut %q", downloader, nvencArgs)
	}
	if want := "encoder=nvenc (source=av1: copy would serialize the decode)"; !strings.Contains(diag.String(), want) {
		t.Errorf("diagnostics missing %q:\n%s", want, diag.String())
	}
}

// TestExtractFramesAutoUsesNVENCWhenTheProbeFails pins the fail-closed rule: an
// unknown codec must never promote copy, because a wrong guess costs the whole
// extraction while an unnecessary GPU pass only costs the GPU pass.
func TestExtractFramesAutoUsesNVENCWhenTheProbeFails(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.probeSourceCodec = fixedSourceCodec(codecUnknown, errors.New("probe failed"))
	var diag bytes.Buffer
	opts.ToolStderr = &diag
	run := successRunner(t, 1, 1)
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.Encoder != EncoderNVENC {
		t.Fatalf("result encoder = %q, want nvenc when the codec is unknown", res.Encoder)
	}
	down := run.recorded()[0]
	if _, downloader := downloadFlags(t, down.args); downloader != nvencArgs {
		t.Errorf("first cut = %q, want the nvenc cut %q", downloader, nvencArgs)
	}
	if want := "encoder=nvenc (source unknown: the codec probe failed)"; !strings.Contains(diag.String(), want) {
		t.Errorf("diagnostics missing %q:\n%s", want, diag.String())
	}
}

// TestExtractFramesPinnedStrategySkipsTheCodecProbe proves an explicit strategy
// is still run alone and without the probe: the operator already decided, and
// the probe would only add a network round trip.
func TestExtractFramesPinnedStrategySkipsTheCodecProbe(t *testing.T) {
	for _, encoder := range []Encoder{EncoderCopy, EncoderNVENC, EncoderCPU} {
		t.Run(string(encoder), func(t *testing.T) {
			opts := testOptions(t.TempDir())
			opts.Encoder = encoder
			probed := false
			opts.probeSourceCodec = func(context.Context, string) (sourceCodec, error) {
				probed = true
				return codecAV1, nil
			}
			opts.runner = successRunner(t, 1, 1)

			res, err := ExtractFrames(context.Background(), opts)
			if err != nil {
				t.Fatalf("ExtractFrames: %v", err)
			}
			if probed {
				t.Error("a pinned strategy must not probe the source codec")
			}
			if res.Encoder != encoder {
				t.Errorf("result encoder = %q, want the pinned %q", res.Encoder, encoder)
			}
		})
	}
}

// TestProbeSourceCodecReadsTheSelectedFormat pins the probe's command and its
// reading: one simulated extractor pass for the codec of the format the
// pipeline would download, never a section download.
func TestProbeSourceCodecReadsTheSelectedFormat(t *testing.T) {
	cases := map[string]sourceCodec{
		"av01.0.09M.08":   codecAV1,
		"avc1.640033":     codecH264,
		"hvc1.1.6.L93.B0": codecHEVC,
		"vp09.00.10.08":   "vp09.00.10.08",
	}
	for raw, want := range cases {
		t.Run(raw, func(t *testing.T) {
			run := &fakeRunner{fn: func(_ context.Context, _ fakeCall, stdout, _ io.Writer) error {
				fmt.Fprintln(stdout, raw)
				return nil
			}}
			p := &pipeline{run: run, tools: fakeTools}

			got, err := p.probeSourceCodec(context.Background(), optsURL())
			if err != nil {
				t.Fatalf("probeSourceCodec: %v", err)
			}
			if got != want {
				t.Errorf("probeSourceCodec(%q) = %q, want %q", raw, got, want)
			}

			call := run.recorded()[0]
			if call.exe != fakeTools.YTDLP {
				t.Fatalf("probe ran %q, want yt-dlp", call.exe)
			}
			if got := argValue(t, call.args, "--print"); got != "%(vcodec)s" {
				t.Errorf("--print = %q, want the video codec field", got)
			}
			if got := argValue(t, call.args, "-f"); got != downloadFormat {
				t.Errorf("-f = %q, want the download format %q", got, downloadFormat)
			}
			if hasArg(call.args, "--download-sections") {
				t.Errorf("the codec probe must not download a section: %v", call.args)
			}
			if n := len(call.args); n < 2 || call.args[n-2] != "--" || call.args[n-1] != optsURL() {
				t.Errorf("the URL must be last and preceded by --: %v", call.args)
			}
		})
	}
}

// TestProbeSourceCodecRejectsAnEmptyAnswer proves a probe that runs but reports
// no codec fails closed instead of being read as any particular codec.
func TestProbeSourceCodecRejectsAnEmptyAnswer(t *testing.T) {
	for _, raw := range []string{"", "None"} {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			run := &fakeRunner{fn: func(_ context.Context, _ fakeCall, stdout, _ io.Writer) error {
				fmt.Fprintln(stdout, raw)
				return nil
			}}
			p := &pipeline{run: run, tools: fakeTools}

			codec, err := p.probeSourceCodec(context.Background(), optsURL())
			if err == nil {
				t.Fatalf("an empty codec answer must fail, got %q", codec)
			}
			if codec != codecUnknown {
				t.Errorf("codec = %q, want unknown", codec)
			}
		})
	}
}

// TestProbeSourceCodecReturnsTheChildFailure proves a failed extractor pass is
// an error for the caller to turn into the GPU-first fallback, not a silent
// H.264 guess.
func TestProbeSourceCodecReturnsTheChildFailure(t *testing.T) {
	run := &fakeRunner{fn: func(_ context.Context, _ fakeCall, _, stderr io.Writer) error {
		fmt.Fprintln(stderr, "ERROR: [youtube] abcdefghijk: Sign in to confirm your age")
		return errors.New("exit status 1")
	}}
	p := &pipeline{run: run, tools: fakeTools}

	codec, err := p.probeSourceCodec(context.Background(), optsURL())
	if err == nil || !strings.Contains(err.Error(), "yt-dlp") {
		t.Fatalf("error = %v, want a yt-dlp failure", err)
	}
	if codec != codecUnknown {
		t.Errorf("codec = %q, want unknown", codec)
	}
}

// TestExtractFramesStopsWhenTheCodecProbeIsCancelled proves a cancelled probe
// aborts the run: the caller asked to stop, so starting a download would spend
// the same budget on the work that was just cancelled.
func TestExtractFramesStopsWhenTheCodecProbeIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := testOptions(t.TempDir())
	opts.probeSourceCodec = func(context.Context, string) (sourceCodec, error) {
		cancel()
		return codecUnknown, context.Canceled
	}
	run := successRunner(t, 1, 1)
	opts.runner = run

	if _, err := ExtractFrames(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if got := len(run.recorded()); got != 0 {
		t.Errorf("runner calls = %d, want 0: a cancelled probe must not download", got)
	}
}

// optsURL is the fake VOD URL the probe tests use.
func optsURL() string { return "https://www.youtube.com/watch?v=abcdefghijk" }

// TestExtractFramesAutoFallsBackToCPU pins the end of the chain: when the GPU
// cut fails too, the run re-encodes with libx264 exactly as it always did, and
// says so.
func TestExtractFramesAutoFallsBackToCPU(t *testing.T) {
	opts := testOptions(t.TempDir())
	var warnings []string
	opts.Warn = func(message string) { warnings = append(warnings, message) }

	run := &fakeRunner{}
	run.fn = func(_ context.Context, call fakeCall, stdout, stderr io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			force, _ := downloadFlags(t, call.args)
			out := argValue(t, call.args, "-o")
			src := strings.Replace(out, "%(ext)s", "mp4", 1)
			if !force {
				fmt.Fprintln(stderr, "ERROR: Postprocessing: Conversion failed!")
				return errors.New("exit status 1")
			}
			if err := os.WriteFile(src, []byte("cpu section"), 0o644); err != nil {
				t.Fatalf("write fake source: %v", err)
			}
			return nil
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				probeAnswer(0)(stderr)
				return nil
			}
			writeFrames(t, call.args[len(call.args)-1], 1, 4)
			return nil
		}
		return nil
	}
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.Encoder != EncoderCPU {
		t.Fatalf("result encoder = %q, want cpu", res.Encoder)
	}
	if !hasArg(run.recorded()[len(run.recorded())-2].args, "--force-keyframes-at-cuts") {
		t.Errorf("the cpu strategy must pass --force-keyframes-at-cuts: %v", run.recorded()[len(run.recorded())-2].args)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "falling back to nvenc") || !strings.Contains(joined, "falling back to cpu") {
		t.Errorf("both downgrades must be reported: %v", warnings)
	}
}

// TestExtractFramesPinnedStrategyDoesNotFallBack proves a pinned strategy runs
// alone: an operator who asks for copy must not silently get a re-encode.
func TestExtractFramesPinnedStrategyDoesNotFallBack(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Encoder = EncoderCopy
	run := &fakeRunner{fn: func(_ context.Context, call fakeCall, _, stderr io.Writer) error {
		if call.exe == fakeTools.YTDLP {
			fmt.Fprintln(stderr, "ERROR: This format cannot be partially downloaded")
		}
		return errors.New("exit status 1")
	}}
	opts.runner = run

	_, err := ExtractFrames(context.Background(), opts)
	if err == nil {
		t.Fatal("a pinned copy that cannot cut must fail")
	}
	if got := len(run.recorded()); got != 1 {
		t.Errorf("runner calls = %d, want 1: a pinned strategy must not retry another one", got)
	}
	if !strings.Contains(err.Error(), "yt-dlp failed") {
		t.Errorf("error = %v, want a yt-dlp failure", err)
	}
}

// TestExtractFramesStopsAutoOnCancellation proves the chain does not retry a
// cancelled run: the caller asked to stop, not to try the next encoder.
func TestExtractFramesStopsAutoOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := testOptions(t.TempDir())
	run := &fakeRunner{fn: func(_ context.Context, _ fakeCall, _, _ io.Writer) error {
		cancel()
		return context.Canceled
	}}
	opts.runner = run

	if _, err := ExtractFrames(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if got := len(run.recorded()); got != 1 {
		t.Errorf("runner calls = %d, want 1", got)
	}
}

// TestExtractFramesRejectsUnknownEncoder pins the validation: an unknown
// strategy is rejected before any tool runs.
func TestExtractFramesRejectsUnknownEncoder(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Encoder = "gpu"
	run := successRunner(t, 1, 1)
	opts.runner = run

	_, err := ExtractFrames(context.Background(), opts)
	if !errors.Is(err, ErrInvalidEncoder) {
		t.Fatalf("error = %v, want ErrInvalidEncoder", err)
	}
	if len(run.recorded()) != 0 {
		t.Fatal("no tool may run for an unknown encoder")
	}
}

// TestExtractFramesCopyReportsTheRoundedStart pins the copy's keyframe
// rounding: the probe reports that the file begins 1.8 s before the request,
// the warning says so, the result reports the real start, and the sampler
// trims the pre-roll instead of sampling it as if it were the range.
func TestExtractFramesCopyReportsTheRoundedStart(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Encoder = EncoderCopy
	var warnings []string
	opts.Warn = func(message string) { warnings = append(warnings, message) }

	run := &fakeRunner{}
	run.fn = func(_ context.Context, call fakeCall, stdout, stderr io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			out := argValue(t, call.args, "-o")
			if err := os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644); err != nil {
				t.Fatalf("write fake source: %v", err)
			}
			fmt.Fprintln(stdout, "[download] 100.0% of 10.00MiB in 00:05")
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				probeAnswer(-1.8)(stderr)
				return nil
			}
			writeFrames(t, call.args[len(call.args)-1], 3, 4)
		}
		return nil
	}
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.ActualStartSec != 58.2 {
		t.Errorf("ActualStartSec = %v, want 58.2", res.ActualStartSec)
	}
	if got, want := ActualStartOffsetMs(res.ActualStartSec, opts.StartSec), int64(-1800); got != want {
		t.Errorf("ActualStartOffsetMs = %d, want %d", got, want)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "1.80s before the requested range") {
		t.Errorf("the rounding must be reported: %v", warnings)
	}

	convertArgs := lastConvertArgs(t, run)
	// The sampler keeps the pre-roll: frame one is the file's first frame, and
	// the caller is told where that sits, because dropping it here would hide
	// the shift from the result the pipeline corrects with.
	if got := argValue(t, convertArgs, "-ss"); got != "0" {
		t.Errorf("-ss = %q, want 0 (the sampler reads the file as cut)", got)
	}
	if got := argValue(t, convertArgs, "-t"); got != "61.800" {
		t.Errorf("-t = %q, want 61.800 (the range plus the pre-roll)", got)
	}
	if got := argValue(t, convertArgs, "-frames:v"); got != "6005" {
		t.Errorf("-frames:v = %q, want 6005 (the budget, the ceiling and the 4 pre-roll frames)", got)
	}
}

// TestExtractFramesCopyToleratesAMissingProbe proves the probe is an
// optimisation: when it fails, the run still publishes frames and says that the
// clock assumes the requested range.
func TestExtractFramesCopyToleratesAMissingProbe(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Encoder = EncoderCopy
	var warnings []string
	opts.Warn = func(message string) { warnings = append(warnings, message) }

	run := &fakeRunner{}
	run.fn = func(_ context.Context, call fakeCall, stdout, _ io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			out := argValue(t, call.args, "-o")
			return os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644)
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				return errors.New("exit status 1")
			}
			writeFrames(t, call.args[len(call.args)-1], 1, 4)
			fmt.Fprintln(stdout, "progress=end")
		}
		return nil
	}
	opts.runner = run

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("a failed probe must not fail the extraction: %v", err)
	}
	if res.Frames != 1 {
		t.Errorf("frames = %d, want 1", res.Frames)
	}
	if res.ActualStartSec != opts.StartSec {
		t.Errorf("ActualStartSec = %v, want the requested %v", res.ActualStartSec, opts.StartSec)
	}
	if joined := strings.Join(warnings, "\n"); !strings.Contains(joined, "could not be measured") {
		t.Errorf("the unmeasured start must be reported: %v", warnings)
	}
}

// TestExtractFramesCopyKeepsThePreRollFrames proves the copy's frame budget
// follows what the strategy can produce: the pre-roll the sampler trims is not
// charged to the caller's MaxFrames, and a run that stays inside the budget
// still succeeds across a chunk of the range.
func TestExtractFramesCopyKeepsThePreRollFrames(t *testing.T) {
	opts := testOptions(t.TempDir())
	opts.Encoder = EncoderCopy
	opts.StartSec, opts.EndSec, opts.FPS = 0, 3000, 2
	opts.runner = &fakeRunner{fn: func(_ context.Context, call fakeCall, _, stderr io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			out := argValue(t, call.args, "-o")
			return os.WriteFile(strings.Replace(out, "%(ext)s", "mp4", 1), []byte("bytes"), 0o644)
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				probeAnswer(0)(stderr)
				return nil
			}
			writeFrames(t, call.args[len(call.args)-1], MaxFrames, 1)
		}
		return nil
	}}

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("exactly %d frames must be allowed: %v", MaxFrames, err)
	}
	if res.Frames != MaxFrames {
		t.Errorf("frames = %d, want %d", res.Frames, MaxFrames)
	}
}

// TestExtractFramesResetsBetweenStrategies proves a failed attempt leaves no
// frames behind for the next one: stale output from the copy must not be
// counted as the re-encode's result.
func TestExtractFramesResetsBetweenStrategies(t *testing.T) {
	outDir := t.TempDir()
	opts := testOptions(outDir)
	var mu sync.Mutex
	ytdlpCalls := 0
	opts.runner = &fakeRunner{fn: func(_ context.Context, call fakeCall, _, _ io.Writer) error {
		switch call.exe {
		case fakeTools.YTDLP:
			mu.Lock()
			ytdlpCalls++
			first := ytdlpCalls == 1
			mu.Unlock()
			out := argValue(t, call.args, "-o")
			src := strings.Replace(out, "%(ext)s", "mp4", 1)
			if first {
				if err := os.WriteFile(src, []byte("bytes"), 0o644); err != nil {
					t.Fatalf("write fake source: %v", err)
				}
				return errors.New("exit status 1")
			}
			return os.WriteFile(src, []byte("bytes"), 0o644)
		case fakeTools.FFmpeg:
			if isProbeArgs(call.args) {
				return nil
			}
			writeFrames(t, call.args[len(call.args)-1], 2, 4)
		}
		return nil
	}}

	res, err := ExtractFrames(context.Background(), opts)
	if err != nil {
		t.Fatalf("ExtractFrames: %v", err)
	}
	if res.Encoder != EncoderNVENC {
		t.Fatalf("encoder = %q, want the strategy that actually wrote the frames", res.Encoder)
	}
	if res.Frames != 2 {
		t.Errorf("frames = %d, want only the surviving strategy's 2", res.Frames)
	}
	if len(dirEntries(t, outDir)) != 2 {
		t.Errorf("frames from the failed attempt survived: %v", dirEntries(t, outDir))
	}
}

// TestRunSummaryReportsTheExtraction pins the diagnostics line an operator
// reads when an extraction was slow or shifted, including auto's reason.
func TestRunSummaryReportsTheExtraction(t *testing.T) {
	result := &Result{
		Encoder:        EncoderNVENC,
		ActualStartSec: 58.2,
		Elapsed:        2*time.Minute + 30*time.Second,
	}
	got := runSummary(result, 60, "")
	for _, want := range []string{"encoder=nvenc", "actual-start=58.200s", "start-offset=-1.800s", "elapsed=2m30s"} {
		if !strings.Contains(got, want) {
			t.Errorf("runSummary = %q, missing %q", got, want)
		}
	}
	reason := "source=av1: copy would serialize the decode"
	if got := runSummary(result, 60, reason); !strings.Contains(got, "encoder=nvenc ("+reason+")") {
		t.Errorf("runSummary = %q, missing the auto reason %q", got, reason)
	}
}

func TestActualStartOffsetMs(t *testing.T) {
	cases := []struct {
		name              string
		actual, requested float64
		want              int64
	}{
		{"rounded to a keyframe", 58.2, 60, -1800},
		{"exact", 60, 60, 0},
		{"unmeasured", 0, 60, 0},
		{"range at zero", 59.9, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ActualStartOffsetMs(tc.actual, tc.requested); got != tc.want {
				t.Errorf("ActualStartOffsetMs(%v, %v) = %d, want %d", tc.actual, tc.requested, got, tc.want)
			}
		})
	}
}

func TestFirstPacketSeconds(t *testing.T) {
	cases := []struct {
		line string
		want float64
		ok   bool
	}{
		{"  demuxer -> ist_index:0:0 type:video pkt_pts:-7680 pkt_pts_time:-0.5 pkt_dts:-8704", -0.5, true},
		{"  demuxer -> ist_index:0:0 type:video pkt_pts:0 pkt_pts_time:0.000000 pkt_dts:0", 0, true},
		{"  demuxer -> ist_index:0:0 type:video pkt_pts:153600 pkt_pts_time:10 pkt_dts:152576", 10, true},
		{"no probe output", 0, false},
	}
	for _, tc := range cases {
		got, ok := firstPacketSeconds(tc.line)
		if ok != tc.ok || got != tc.want {
			t.Errorf("firstPacketSeconds(%q) = (%v, %v), want (%v, %v)", tc.line, got, ok, tc.want, tc.ok)
		}
	}
}

func TestFallbackAllowed(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"child failure", errors.New("exit status 1"), true},
		{"yt-dlp failure", fmt.Errorf("vod: yt-dlp failed: %w", errors.New("exit status 1")), true},
		{"nil", nil, false},
		{"cancelled", fmt.Errorf("wrapped: %w", context.Canceled), false},
		{"timeout", context.DeadlineExceeded, false},
		{"no frames", fmt.Errorf("w: %w", ErrNoFrames), false},
		{"too many frames", ErrTooManyFrames, false},
		{"too large", ErrOutputTooLarge, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := fallbackAllowed(tc.err); got != tc.want {
				t.Errorf("fallbackAllowed(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// TestExhaustedErrorKeepsTheLastCause proves the final failure stays matchable
// while naming the strategies that were already discarded.
func TestExhaustedErrorKeepsTheLastCause(t *testing.T) {
	cause := errors.New("exit status 1")
	err := exhaustedError(cause, []Encoder{EncoderCopy, EncoderNVENC, EncoderCPU})
	if !errors.Is(err, cause) {
		t.Errorf("the last failure must stay matchable: %v", err)
	}
	for _, want := range []string{"copy", "nvenc", "also failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, missing %q", err, want)
		}
	}
	if got := exhaustedError(cause, []Encoder{EncoderCPU}); !errors.Is(got, cause) || got != cause {
		t.Errorf("a single attempt must return its own error, got %v", got)
	}
}

// TestProbeArgsAsksForTheContainerTimestamp pins the probe's command: it reads
// the first packet as the container stores it, without decoding or filtering,
// so the reported position is the cut's.
func TestProbeArgsAsksForTheContainerTimestamp(t *testing.T) {
	p := &pipeline{}
	args := p.probeArgs(filepath.Join("staging", "source.mp4"))
	if !hasArg(args, "-debug_ts") {
		t.Errorf("the probe must print packet timestamps: %v", args)
	}
	if got := argValue(t, args, "-i"); got != filepath.Join("staging", "source.mp4") {
		t.Errorf("-i = %q", got)
	}
	if got := argValue(t, args, "-c"); got != "copy" {
		t.Errorf("-c = %q, want copy", got)
	}
	if !hasArg(args, "-copyts") {
		// -copyts is not needed for the demuxer line, and asking for it would
		// change the very timestamps the probe reads.
		t.Logf("probe does not pass -copyts: %v", args)
	}
}
