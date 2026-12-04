package service

import (
	"encoding/base64"
	"errors"

	"github.com/sitne/vlreplay/internal/videoexport"
)

// VideoExportStartRequest describes a browser-rendered MP4 export.
type VideoExportStartRequest struct {
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FPS      int    `json:"fps"`
	Quality  string `json:"quality"`
	Filename string `json:"filename,omitempty"`
}

// Video export result shapes are shared with the videoexport package so the
// MyGo bindings, the JSON tags, and the HTTP routes never drift.
type (
	// VideoExportStartResult is the payload returned by StartVideoExport.
	VideoExportStartResult = videoexport.StartResult
	// VideoExportFrameResult is the payload returned by WriteVideoExportFrames.
	VideoExportFrameResult = videoexport.FrameResult
	// VideoExportFinishResult is the payload returned by FinishVideoExport.
	VideoExportFinishResult = videoexport.FinishResult
)

// errVideoExportUnavailable is returned when the service was built without an
// export manager.
var errVideoExportUnavailable = &videoexport.Error{Status: 503, Message: "video export is not available"}

// GetVideoExportCapabilities reports whether this machine can encode MP4 and
// which sizes, frame rates, and quality presets are accepted.
func (s *ReplayService) GetVideoExportCapabilities() videoexport.Capabilities {
	if s.exports == nil {
		// Capabilities only probes the PATH, so a throwaway manager is enough.
		return videoexport.NewManager("").Capabilities()
	}
	return s.exports.Capabilities()
}

// StartVideoExport validates the request and spawns the ffmpeg encoder.
func (s *ReplayService) StartVideoExport(req VideoExportStartRequest) (*VideoExportStartResult, error) {
	if s.exports == nil {
		return nil, errVideoExportUnavailable
	}
	return s.exports.Start(req.Width, req.Height, req.FPS, req.Quality, req.Filename)
}

// WriteVideoExportFrames appends one batch of base64-encoded concatenated JPEG
// frames to the running export (desktop MyGo path).
func (s *ReplayService) WriteVideoExportFrames(exportID string, framesBase64 string, frameCount int) (*VideoExportFrameResult, error) {
	if s.exports == nil {
		return nil, errVideoExportUnavailable
	}
	if int64(base64.StdEncoding.DecodedLen(len(framesBase64))) > videoexport.MaxBatchBytes {
		return nil, &videoexport.Error{Status: 413, Message: "frame batch is too large"}
	}
	payload, err := base64.StdEncoding.DecodeString(framesBase64)
	if err != nil {
		return nil, &videoexport.Error{Status: 400, Message: "invalid base64 frame payload"}
	}
	return s.exports.WriteFrames(exportID, payload, frameCount)
}

// FinishVideoExport closes the encoder, waits for it, and returns the finished file.
func (s *ReplayService) FinishVideoExport(exportID string) (*VideoExportFinishResult, error) {
	if s.exports == nil {
		return nil, errVideoExportUnavailable
	}
	return s.exports.Finish(exportID)
}

// CancelVideoExport aborts an in-progress export and removes its partial files.
func (s *ReplayService) CancelVideoExport(exportID string) error {
	if s.exports == nil {
		return errVideoExportUnavailable
	}
	return s.exports.Cancel(exportID)
}

// SaveVideoExport opens the native "save a copy" dialog for a finished export
// (desktop only) and returns the saved path, or "" when the user cancelled.
func (s *ReplayService) SaveVideoExport(exportID string) (string, error) {
	if s.saveVideo == nil {
		return "", errors.New("native save dialog is only available in desktop mode")
	}
	if s.exports == nil {
		return "", errVideoExportUnavailable
	}
	sourcePath, downloadName, err := s.exports.DownloadPath(exportID)
	if err != nil {
		return "", err
	}
	return s.saveVideo(sourcePath, downloadName)
}
