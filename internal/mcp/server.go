// Package mcp implements a zero-dependency stdio JSON-RPC 2.0 Model Context
// Protocol (MCP) server for vlreplay (`vlreplay mcp`), exposing deterministic
// scouting tools, replay resources, prompts and a playbook schema to opencode,
// DSH, Antigravity, Claude, and other MCP-compatible harnesses.
//
// Protocol notes:
//   - Requests are line-delimited JSON-RPC 2.0 on stdin/stdout. Logs are never
//     written to stdout.
//   - Invalid parameters return the JSON-RPC -32602 error; tool execution
//     failures return an MCP CallToolResult with isError true, so a client can
//     tell a recoverable tool error from a protocol failure.
//   - Notifications never execute tools. Requests other than ping/initialize
//     are rejected with -32002 until initialize succeeds.
//   - An over-long request line produces a JSON-RPC -32600 error and the server
//     keeps running instead of exiting.
package mcp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/sitne/vlreplay/internal/assets"
	"github.com/sitne/vlreplay/internal/config"
	"github.com/sitne/vlreplay/internal/library"
)

const (
	protocolVersion = "2024-11-05"
	serverName      = "vlreplay"

	// defaultMaxRequestLine bounds one incoming JSON-RPC line. A larger line
	// produces an error response instead of terminating the server.
	defaultMaxRequestLine = 8 << 20
)

// JSON-RPC 2.0 / MCP error codes used by the server.
const (
	codeParseError           = -32700
	codeInvalidRequest       = -32600
	codeMethodNotFound       = -32601
	codeInvalidParams        = -32602
	codeInternalError        = -32603
	codeResourceNotFound     = -32002
	codeServerNotInitialized = -32002
)

// ServerOptions configures a Server.
type ServerOptions struct {
	Paths config.Paths
	// Version is reported as serverInfo.version. Empty means the build
	// version, falling back to "0.1.0".
	Version string
	// MaxRequestLine overrides defaultMaxRequestLine (tests use a small cap).
	MaxRequestLine int
	// ScoutingRoot overrides <DataDir>/scouting, the root that export reads
	// from and writes to. Tests set a temporary directory.
	ScoutingRoot string
}

// Server serves MCP JSON-RPC 2.0 requests over an io.Reader/io.Writer pair.
type Server struct {
	paths          config.Paths
	lib            *library.Store
	assets         *assets.Store
	version        string
	maxRequestLine int
	scoutingRoot   string
	initialized    bool
	clientReady    bool

	metaOnce    sync.Once
	meta        *assets.Metadata
	agentsOnce  sync.Once
	knownAgents []string
}

// NewServer constructs an MCP server wired to the shared vlreplay stores.
func NewServer(paths config.Paths) *Server {
	return NewServerWithOptions(ServerOptions{Paths: paths})
}

// NewServerWithOptions constructs an MCP server with explicit options.
func NewServerWithOptions(opts ServerOptions) *Server {
	version := strings.TrimSpace(opts.Version)
	if version == "" {
		version = buildVersion()
	}
	maxLine := opts.MaxRequestLine
	if maxLine <= 0 {
		maxLine = defaultMaxRequestLine
	}
	root := opts.ScoutingRoot
	if root == "" && opts.Paths.DataDir != "" {
		root = filepath.Join(opts.Paths.DataDir, "scouting")
	}
	return &Server{
		paths:          opts.Paths,
		lib:            library.NewStore(opts.Paths),
		assets:         assets.NewStore(opts.Paths),
		version:        version,
		maxRequestLine: maxLine,
		scoutingRoot:   root,
	}
}

// buildVersion reports a usable server version. Release builds inject
// main.appVersion, which this package cannot see; callers can pass Version.
func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		v := strings.TrimPrefix(strings.TrimSpace(bi.Main.Version), "v")
		if v != "" && v != "(devel)" {
			return v
		}
	}
	return "0.1.0"
}

// rpcRequest is one incoming JSON-RPC request. ID is kept as raw JSON so a
// numeric or string id is echoed byte-for-byte and an absent id distinguishes a
// notification from a request.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

// rpcResponse is one outgoing JSON-RPC response. ID intentionally has no
// omitempty: protocol errors carry "id":null as JSON-RPC requires.
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// badParamsError marks a request whose parameters are invalid (-32602).
type badParamsError struct {
	message string
}

func (e *badParamsError) Error() string { return e.message }

func invalidParams(format string, args ...any) error {
	return &badParamsError{message: fmt.Sprintf(format, args...)}
}

// resourceNotFoundError marks an unknown resource URI (-32002).
type resourceNotFoundError struct {
	uri string
}

func (e *resourceNotFoundError) Error() string { return "resource not found: " + e.uri }

func errorResponse(id json.RawMessage, code int, message string) rpcResponse {
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	}
}

func resultResponse(id json.RawMessage, result any) rpcResponse {
	return rpcResponse{JSONRPC: "2.0", ID: id, Result: result}
}

// ServeStdio runs the MCP server loop on in/out until EOF.
func (s *Server) ServeStdio(in io.Reader, out io.Writer) error {
	br := bufio.NewReaderSize(in, 64*1024)
	enc := json.NewEncoder(out)
	for {
		line, eof, tooLong, err := s.readLine(br)
		if err != nil {
			return err
		}
		if tooLong {
			if err := enc.Encode(errorResponse(nil, codeInvalidRequest,
				fmt.Sprintf("request exceeds the %d-byte line limit", s.maxRequestLine))); err != nil {
				return err
			}
			if eof {
				return nil
			}
			continue
		}
		if len(bytes.TrimSpace(line)) > 0 {
			if err := s.processLine(line, enc); err != nil {
				return err
			}
		}
		if eof {
			return nil
		}
	}
}

// readLine reads one line with a hard size cap. When the cap is exceeded the
// rest of the line is drained and tooLong is reported so the caller can send an
// error and keep serving.
func (s *Server) readLine(br *bufio.Reader) (line []byte, eof, tooLong bool, err error) {
	buf := make([]byte, 0, 4096)
	for {
		chunk, e := br.ReadSlice('\n')
		if len(buf)+len(chunk) > s.maxRequestLine {
			for e == bufio.ErrBufferFull {
				_, e = br.ReadSlice('\n')
			}
			switch e {
			case nil:
				return nil, false, true, nil
			case io.EOF:
				return nil, true, true, nil
			case bufio.ErrBufferFull:
				continue
			default:
				return nil, false, true, e
			}
		}
		buf = append(buf, chunk...)
		switch e {
		case nil:
			return bytes.TrimRight(buf, "\r\n"), false, false, nil
		case bufio.ErrBufferFull:
			continue
		case io.EOF:
			return bytes.TrimRight(buf, "\r\n"), true, false, nil
		default:
			return nil, false, false, e
		}
	}
}

// processLine decodes and dispatches one line.
func (s *Server) processLine(line []byte, enc *json.Encoder) error {
	trimmed := bytes.TrimSpace(line)
	if !json.Valid(trimmed) {
		return enc.Encode(errorResponse(nil, codeParseError, "parse error: invalid JSON"))
	}
	if trimmed[0] == '[' {
		return enc.Encode(errorResponse(nil, codeInvalidRequest, "invalid request: batch requests are not supported"))
	}
	if trimmed[0] != '{' {
		return enc.Encode(errorResponse(nil, codeInvalidRequest, "invalid request: expected a JSON object"))
	}
	var req rpcRequest
	if err := json.Unmarshal(trimmed, &req); err != nil {
		return enc.Encode(errorResponse(nil, codeInvalidRequest, "invalid request: "+err.Error()))
	}
	if len(req.ID) == 0 {
		// Notification-shaped: never execute a tool or method.
		if strings.TrimSpace(req.Method) == "" {
			return enc.Encode(errorResponse(nil, codeInvalidRequest, "invalid request: method is required"))
		}
		s.handleNotification(req.Method)
		return nil
	}
	if string(bytes.TrimSpace(req.ID)) == "null" {
		// "id": null is not a usable request id. Treat it as notification-shaped
		// rather than executing a method whose result nobody could correlate.
		s.handleNotification(req.Method)
		return nil
	}
	if req.JSONRPC != "2.0" {
		return enc.Encode(errorResponse(req.ID, codeInvalidRequest, `invalid request: jsonrpc must be "2.0"`))
	}
	if strings.TrimSpace(req.Method) == "" {
		return enc.Encode(errorResponse(req.ID, codeInvalidRequest, "invalid request: method is required"))
	}
	return enc.Encode(s.handle(req))
}

// handleNotification records the lifecycle notifications this server cares
// about. No notification ever executes a tool.
func (s *Server) handleNotification(method string) {
	switch method {
	case "notifications/initialized":
		s.clientReady = true
	case "notifications/cancelled":
		// Synchronous server: nothing to cancel.
	default:
		// Unknown notifications are ignored by design.
	}
}

// handle dispatches one initialized request.
func (s *Server) handle(req rpcRequest) rpcResponse {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "ping":
		return resultResponse(req.ID, map[string]any{})
	}
	if !s.initialized {
		return errorResponse(req.ID, codeServerNotInitialized,
			"server not initialized: send initialize before other requests")
	}
	switch req.Method {
	case "tools/list":
		return resultResponse(req.ID, map[string]any{"tools": toolDefinitions()})
	case "tools/call":
		result, err := s.callTool(req.Params)
		return s.resultOrError(req.ID, result, err)
	case "resources/list":
		return resultResponse(req.ID, map[string]any{"resources": resourceDefinitions()})
	case "resources/read":
		result, err := s.readResource(req.Params)
		return s.resultOrError(req.ID, result, err)
	case "prompts/list":
		return resultResponse(req.ID, map[string]any{"prompts": promptDefinitions()})
	case "prompts/get":
		result, err := s.getPrompt(req.Params)
		return s.resultOrError(req.ID, result, err)
	default:
		return errorResponse(req.ID, codeMethodNotFound, "method not found: "+req.Method)
	}
}

// resultOrError converts a handler error into the right JSON-RPC error shape.
func (s *Server) resultOrError(id json.RawMessage, result any, err error) rpcResponse {
	if err == nil {
		return resultResponse(id, result)
	}
	var bp *badParamsError
	if errors.As(err, &bp) {
		return errorResponse(id, codeInvalidParams, bp.Error())
	}
	var rnf *resourceNotFoundError
	if errors.As(err, &rnf) {
		return errorResponse(id, codeResourceNotFound, rnf.Error())
	}
	return errorResponse(id, codeInternalError, err.Error())
}

// handleInitialize answers initialize and marks the server initialized.
func (s *Server) handleInitialize(req rpcRequest) rpcResponse {
	params, err := decodeParamsObject(req.Params)
	if err != nil {
		return errorResponse(req.ID, codeInvalidParams, "initialize: "+err.Error())
	}
	requested, _ := params["protocolVersion"].(string)
	// The server picks the version it supports; a client that only speaks a
	// different revision must disconnect.
	version := protocolVersion
	if requested != "" && requested == protocolVersion {
		version = requested
	}
	s.initialized = true
	return resultResponse(req.ID, map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"resources": map[string]any{"subscribe": false, "listChanged": false},
			"prompts":   map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{
			"name":    serverName,
			"version": s.version,
		},
		"instructions": serverInstructions,
	})
}

// decodeParamsObject decodes params as an object; nil or null means empty.
// Unknown keys are ignored because MCP reserves params._meta.
func decodeParamsObject(raw json.RawMessage) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return map[string]any{}, nil
	}
	var out map[string]any
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return nil, fmt.Errorf("params must be a JSON object: %w", err)
	}
	if out == nil {
		out = map[string]any{}
	}
	return out, nil
}

// RunStdio launches the MCP server bound to os.Stdin and os.Stdout. An optional
// version string overrides the reported server version (release builds pass
// main.appVersion); existing callers may keep passing only paths.
func RunStdio(paths config.Paths, version ...string) error {
	opts := ServerOptions{Paths: paths}
	if len(version) > 0 {
		opts.Version = version[0]
	}
	return NewServerWithOptions(opts).ServeStdio(os.Stdin, os.Stdout)
}
