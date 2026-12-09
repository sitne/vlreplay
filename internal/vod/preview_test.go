package vod

import (
	"context"
	"image"
	"math"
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
