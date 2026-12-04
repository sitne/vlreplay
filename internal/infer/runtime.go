//go:build windows

package infer

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/windows"
)

const (
	// ortAPIVersion is ORT_API_VERSION from onnxruntime_c_api.h v1.23.2.
	// GetApi returns null when the loaded runtime is older than this.
	ortAPIVersion = 23

	ortLoggingLevelWarning = 2
	ortArenaAllocator      = 1
	ortMemTypeDefault      = 0
	onnxTensorElementFloat = 1

	// maxTensorElements caps output allocation so a bogus model cannot ask
	// for an unbounded slice.
	maxTensorElements = 1 << 26
)

// ortStatus is an opaque OrtStatus*. A null pointer means success.
type ortStatus struct{}

// ortAPIBase mirrors the two-function OrtApiBase struct returned by
// OrtGetApiBase. Both fields are C function pointers.
type ortAPIBase struct {
	getAPI           uintptr
	getVersionString uintptr
}

// ortAPILayout is the prefix of OrtApi (onnxruntime_c_api.h v1.23.2) that this
// spike calls. OrtApi is an array of function pointers, so every slot is
// uintptr-sized and the offsets are the array indices from the C header. The
// trailing slots after ReleaseSessionOptions are not modelled.
type ortAPILayout struct {
	_               [2]uintptr // 0 CreateStatus, 1 GetErrorCode
	GetErrorMessage uintptr    // 2

	CreateEnv uintptr // 3

	_ [3]uintptr // 4 CreateEnvWithCustomLogger, 5 EnableTelemetryEvents, 6 DisableTelemetryEvents

	CreateSession uintptr // 7

	_ [1]uintptr // 8 CreateSessionFromArray

	Run                  uintptr // 9
	CreateSessionOptions uintptr // 10

	_ [38]uintptr // 11..48 CreateRunOptions .. CreateTensorAsOrtValue

	CreateTensorWithDataAsOrtValue uintptr // 49

	_ [1]uintptr // 50 IsTensor

	GetTensorMutableData uintptr // 51

	_ [8]uintptr // 52..59 FillStringTensor .. SetDimensions

	GetTensorElementType       uintptr // 60
	GetDimensionsCount         uintptr // 61
	GetDimensions              uintptr // 62
	GetSymbolicDimensions      uintptr // 63
	GetTensorShapeElementCount uintptr // 64
	GetTensorTypeAndShape      uintptr // 65

	_ [3]uintptr // 66 GetTypeInfo, 67 GetValueType, 68 CreateMemoryInfo

	CreateCpuMemoryInfo uintptr // 69

	_ [22]uintptr // 70..91 CompareMemoryInfo .. KernelContext_GetOutput

	ReleaseEnv                    uintptr    // 92
	ReleaseStatus                 uintptr    // 93
	ReleaseMemoryInfo             uintptr    // 94
	ReleaseSession                uintptr    // 95
	ReleaseValue                  uintptr    // 96
	_                             [2]uintptr // 97 ReleaseRunOptions, 98 ReleaseTypeInfo
	ReleaseTensorTypeAndShapeInfo uintptr    // 99
	ReleaseSessionOptions         uintptr    // 100
}

// ortAPI holds typed call gates for the OrtApi slots above. purego.RegisterFunc
// turns each raw function pointer into a normal Go function value.
type ortAPI struct {
	GetErrorMessage func(status *ortStatus) *byte

	CreateEnv            func(logLevel int32, logID *byte, out *unsafe.Pointer) *ortStatus
	CreateSession        func(env unsafe.Pointer, modelPath *uint16, options unsafe.Pointer, out *unsafe.Pointer) *ortStatus
	Run                  func(session unsafe.Pointer, runOptions unsafe.Pointer, inputNames **byte, inputs *unsafe.Pointer, inputLen uintptr, outputNames **byte, outputLen uintptr, outputs *unsafe.Pointer) *ortStatus
	CreateSessionOptions func(out *unsafe.Pointer) *ortStatus

	CreateTensorWithDataAsOrtValue func(memoryInfo unsafe.Pointer, data unsafe.Pointer, dataLen uintptr, shape *int64, shapeLen uintptr, elemType int32, out *unsafe.Pointer) *ortStatus
	GetTensorMutableData           func(value unsafe.Pointer, out *unsafe.Pointer) *ortStatus

	GetTensorElementType       func(info unsafe.Pointer, out *int32) *ortStatus
	GetDimensionsCount         func(info unsafe.Pointer, out *uintptr) *ortStatus
	GetDimensions              func(info unsafe.Pointer, dims *int64, dimsLen uintptr) *ortStatus
	GetTensorShapeElementCount func(info unsafe.Pointer, out *uintptr) *ortStatus
	GetTensorTypeAndShape      func(value unsafe.Pointer, out *unsafe.Pointer) *ortStatus

	CreateCpuMemoryInfo func(allocatorType int32, memType int32, out *unsafe.Pointer) *ortStatus

	ReleaseEnv                    func(env unsafe.Pointer)
	ReleaseStatus                 func(status *ortStatus)
	ReleaseMemoryInfo             func(info unsafe.Pointer)
	ReleaseSession                func(session unsafe.Pointer)
	ReleaseValue                  func(value unsafe.Pointer)
	ReleaseTensorTypeAndShapeInfo func(info unsafe.Pointer)
	ReleaseSessionOptions         func(options unsafe.Pointer)
}

func bindAPI(layout *ortAPILayout) *ortAPI {
	api := &ortAPI{}
	purego.RegisterFunc(&api.GetErrorMessage, layout.GetErrorMessage)
	purego.RegisterFunc(&api.CreateEnv, layout.CreateEnv)
	purego.RegisterFunc(&api.CreateSession, layout.CreateSession)
	purego.RegisterFunc(&api.Run, layout.Run)
	purego.RegisterFunc(&api.CreateSessionOptions, layout.CreateSessionOptions)
	purego.RegisterFunc(&api.CreateTensorWithDataAsOrtValue, layout.CreateTensorWithDataAsOrtValue)
	purego.RegisterFunc(&api.GetTensorMutableData, layout.GetTensorMutableData)
	purego.RegisterFunc(&api.GetTensorElementType, layout.GetTensorElementType)
	purego.RegisterFunc(&api.GetDimensionsCount, layout.GetDimensionsCount)
	purego.RegisterFunc(&api.GetDimensions, layout.GetDimensions)
	purego.RegisterFunc(&api.GetTensorShapeElementCount, layout.GetTensorShapeElementCount)
	purego.RegisterFunc(&api.GetTensorTypeAndShape, layout.GetTensorTypeAndShape)
	purego.RegisterFunc(&api.CreateCpuMemoryInfo, layout.CreateCpuMemoryInfo)
	purego.RegisterFunc(&api.ReleaseEnv, layout.ReleaseEnv)
	purego.RegisterFunc(&api.ReleaseStatus, layout.ReleaseStatus)
	purego.RegisterFunc(&api.ReleaseMemoryInfo, layout.ReleaseMemoryInfo)
	purego.RegisterFunc(&api.ReleaseSession, layout.ReleaseSession)
	purego.RegisterFunc(&api.ReleaseValue, layout.ReleaseValue)
	purego.RegisterFunc(&api.ReleaseTensorTypeAndShapeInfo, layout.ReleaseTensorTypeAndShapeInfo)
	purego.RegisterFunc(&api.ReleaseSessionOptions, layout.ReleaseSessionOptions)
	return api
}

func loadRuntime(dllPath string) (*ortAPI, windows.Handle, string, error) {
	if strings.TrimSpace(dllPath) == "" {
		return nil, 0, "", fmt.Errorf("%w: empty path", ErrRuntimeMissing)
	}
	if st, err := os.Stat(dllPath); err != nil {
		return nil, 0, "", fmt.Errorf("%w: %s: %v", ErrRuntimeMissing, dllPath, err)
	} else if st.IsDir() {
		return nil, 0, "", fmt.Errorf("%w: %s is a directory", ErrRuntimeMissing, dllPath)
	}

	// LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR lets onnxruntime.dll resolve sibling
	// DLLs (for example onnxruntime_providers_shared.dll) from its own
	// directory instead of the process working directory.
	handle, err := windows.LoadLibraryEx(dllPath, 0,
		windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_DEFAULT_DIRS)
	if err != nil {
		return nil, 0, "", fmt.Errorf("infer: load ONNX Runtime %s: %w", dllPath, err)
	}

	proc, err := windows.GetProcAddress(handle, "OrtGetApiBase")
	if err != nil {
		windows.FreeLibrary(handle)
		return nil, 0, "", fmt.Errorf("infer: %s does not export OrtGetApiBase: %w", dllPath, err)
	}
	var getAPIBase func() unsafe.Pointer
	purego.RegisterFunc(&getAPIBase, proc)

	basePtr := getAPIBase()
	if basePtr == nil {
		windows.FreeLibrary(handle)
		return nil, 0, "", fmt.Errorf("infer: OrtGetApiBase returned nil")
	}
	base := (*ortAPIBase)(basePtr)

	var getAPI func(version uint32) unsafe.Pointer
	purego.RegisterFunc(&getAPI, base.getAPI)
	apiPtr := getAPI(ortAPIVersion)
	if apiPtr == nil {
		windows.FreeLibrary(handle)
		return nil, 0, "", fmt.Errorf("infer: ONNX Runtime does not support C API version %d (update the pinned runtime)", ortAPIVersion)
	}

	var getVersionString func() *byte
	purego.RegisterFunc(&getVersionString, base.getVersionString)
	version := windows.BytePtrToString(getVersionString())

	layout := (*ortAPILayout)(apiPtr)
	if layout.ReleaseSessionOptions == 0 {
		windows.FreeLibrary(handle)
		return nil, 0, "", fmt.Errorf("infer: OrtApi struct is shorter than expected; cannot use C API version %d", ortAPIVersion)
	}
	return bindAPI(layout), handle, version, nil
}

// Session owns one OrtEnv and one OrtSession for a single-input,
// single-output float32 model.
type Session struct {
	mu sync.Mutex

	api     *ortAPI
	module  windows.Handle
	version string

	env        unsafe.Pointer
	session    unsafe.Pointer
	memoryInfo unsafe.Pointer

	inputName  string
	outputName string
	closed     bool
}

// Open resolves the runtime and model from dataDir (with the env overrides
// documented on ResolveRuntime and ResolveModel) and creates a session.
// Empty inputName/outputName default to "input"/"output".
func Open(ctx context.Context, dataDir, inputName, outputName string) (*Session, error) {
	modelPath, err := ResolveModel(dataDir)
	if err != nil {
		return nil, err
	}
	runtimePath, err := ResolveRuntime(ctx, dataDir)
	if err != nil {
		return nil, err
	}
	return NewSession(runtimePath, modelPath, inputName, outputName)
}

// NewSession loads runtimePath and creates an OrtSession over modelPath. The
// model must have one float32 input and one float32 output with the given
// names; the shape is not fixed here.
func NewSession(runtimePath, modelPath, inputName, outputName string) (*Session, error) {
	if strings.TrimSpace(runtimePath) == "" {
		return nil, fmt.Errorf("%w: empty path", ErrRuntimeMissing)
	}
	if st, err := os.Stat(runtimePath); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrRuntimeMissing, runtimePath, err)
	} else if st.IsDir() {
		return nil, fmt.Errorf("%w: %s is a directory", ErrRuntimeMissing, runtimePath)
	}
	if strings.TrimSpace(modelPath) == "" {
		return nil, fmt.Errorf("%w: empty path", ErrModelMissing)
	}
	if st, err := os.Stat(modelPath); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrModelMissing, modelPath, err)
	} else if st.IsDir() {
		return nil, fmt.Errorf("%w: %s is a directory", ErrModelMissing, modelPath)
	}
	if inputName == "" {
		inputName = "input"
	}
	if outputName == "" {
		outputName = "output"
	}

	api, handle, version, err := loadRuntime(runtimePath)
	if err != nil {
		return nil, err
	}
	session := &Session{
		api:        api,
		module:     handle,
		version:    version,
		inputName:  inputName,
		outputName: outputName,
	}
	if err := session.init(modelPath); err != nil {
		session.closeResources()
		return nil, err
	}
	return session, nil
}

func (s *Session) init(modelPath string) error {
	logID, err := windows.BytePtrFromString("vlreplay")
	if err != nil {
		return fmt.Errorf("infer: encode log id: %w", err)
	}
	if err := s.checkStatus("CreateEnv", s.api.CreateEnv(ortLoggingLevelWarning, logID, &s.env)); err != nil {
		return err
	}
	runtime.KeepAlive(logID)

	var options unsafe.Pointer
	if err := s.checkStatus("CreateSessionOptions", s.api.CreateSessionOptions(&options)); err != nil {
		return err
	}
	defer s.api.ReleaseSessionOptions(options)

	modelPathPtr, err := windows.UTF16PtrFromString(modelPath)
	if err != nil {
		return fmt.Errorf("infer: encode model path: %w", err)
	}
	if err := s.checkStatus("CreateSession", s.api.CreateSession(s.env, modelPathPtr, options, &s.session)); err != nil {
		return err
	}
	runtime.KeepAlive(modelPathPtr)
	if err := s.checkStatus("CreateCpuMemoryInfo", s.api.CreateCpuMemoryInfo(ortArenaAllocator, ortMemTypeDefault, &s.memoryInfo)); err != nil {
		return err
	}
	return nil
}

// Run feeds input as a float32 tensor with shape and returns the single float32
// output tensor. input and shape must describe the same number of elements.
func (s *Session) Run(input []float32, shape []int64) ([]float32, []int64, error) {
	if len(shape) == 0 {
		return nil, nil, fmt.Errorf("infer: input shape is empty")
	}
	var elements int64 = 1
	for _, dim := range shape {
		if dim <= 0 {
			return nil, nil, fmt.Errorf("infer: input shape %v has a non-positive dimension", shape)
		}
		if elements > maxTensorElements/dim {
			return nil, nil, fmt.Errorf("infer: input shape %v is too large", shape)
		}
		elements *= dim
	}
	if int64(len(input)) != elements {
		return nil, nil, fmt.Errorf("infer: input has %d values but shape %v needs %d", len(input), shape, elements)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil, ErrSessionClosed
	}

	inputName, err := windows.BytePtrFromString(s.inputName)
	if err != nil {
		return nil, nil, fmt.Errorf("infer: encode input name: %w", err)
	}
	outputName, err := windows.BytePtrFromString(s.outputName)
	if err != nil {
		return nil, nil, fmt.Errorf("infer: encode output name: %w", err)
	}

	var inputValue unsafe.Pointer
	if err := s.checkStatus("CreateTensorWithDataAsOrtValue", s.api.CreateTensorWithDataAsOrtValue(
		s.memoryInfo,
		unsafe.Pointer(&input[0]),
		uintptr(len(input))*unsafe.Sizeof(input[0]),
		&shape[0],
		uintptr(len(shape)),
		onnxTensorElementFloat,
		&inputValue,
	)); err != nil {
		return nil, nil, err
	}
	defer s.api.ReleaseValue(inputValue)

	inputs := []unsafe.Pointer{inputValue}
	var outputValue unsafe.Pointer
	status := s.api.Run(s.session, nil, &inputName, &inputs[0], 1, &outputName, 1, &outputValue)
	// ORT reads input, shape and the name arrays during Run only; keep the
	// caller's buffers alive until the call has returned.
	runtime.KeepAlive(input)
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(shape)
	runtime.KeepAlive(inputName)
	runtime.KeepAlive(outputName)
	if err := s.checkStatus("Run", status); err != nil {
		return nil, nil, err
	}
	defer s.api.ReleaseValue(outputValue)

	var info unsafe.Pointer
	if err := s.checkStatus("GetTensorTypeAndShape", s.api.GetTensorTypeAndShape(outputValue, &info)); err != nil {
		return nil, nil, err
	}
	defer s.api.ReleaseTensorTypeAndShapeInfo(info)

	var elemType int32
	if err := s.checkStatus("GetTensorElementType", s.api.GetTensorElementType(info, &elemType)); err != nil {
		return nil, nil, err
	}
	if elemType != onnxTensorElementFloat {
		return nil, nil, fmt.Errorf("infer: output tensor is %d, want float32 (%d)", elemType, onnxTensorElementFloat)
	}

	var dimsCount uintptr
	if err := s.checkStatus("GetDimensionsCount", s.api.GetDimensionsCount(info, &dimsCount)); err != nil {
		return nil, nil, err
	}
	if dimsCount > 32 {
		return nil, nil, fmt.Errorf("infer: output tensor has %d dimensions", dimsCount)
	}
	dims := make([]int64, int(dimsCount))
	if dimsCount > 0 {
		if err := s.checkStatus("GetDimensions", s.api.GetDimensions(info, &dims[0], dimsCount)); err != nil {
			return nil, nil, err
		}
	}

	var count uintptr
	if err := s.checkStatus("GetTensorShapeElementCount", s.api.GetTensorShapeElementCount(info, &count)); err != nil {
		return nil, nil, err
	}
	if count > maxTensorElements {
		return nil, nil, fmt.Errorf("infer: output tensor has %d elements; refusing to allocate", count)
	}
	if count == 0 {
		return []float32{}, dims, nil
	}

	var outputData unsafe.Pointer
	if err := s.checkStatus("GetTensorMutableData", s.api.GetTensorMutableData(outputValue, &outputData)); err != nil {
		return nil, nil, err
	}
	if outputData == nil {
		return nil, nil, fmt.Errorf("infer: output tensor has no data pointer")
	}
	output := make([]float32, int(count))
	copy(output, unsafe.Slice((*float32)(outputData), int(count)))
	return output, dims, nil
}

// Version reports the ONNX Runtime version string returned by the loaded DLL.
func (s *Session) Version() string {
	return s.version
}

// Close releases the OrtSession, OrtEnv and the DLL. It is safe to call more
// than once.
func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.closeResources()
	return nil
}

func (s *Session) closeResources() {
	if s.memoryInfo != nil {
		s.api.ReleaseMemoryInfo(s.memoryInfo)
		s.memoryInfo = nil
	}
	if s.session != nil {
		s.api.ReleaseSession(s.session)
		s.session = nil
	}
	if s.env != nil {
		s.api.ReleaseEnv(s.env)
		s.env = nil
	}
	if s.module != 0 {
		windows.FreeLibrary(s.module)
		s.module = 0
	}
}

func (s *Session) checkStatus(op string, status *ortStatus) error {
	if status == nil {
		return nil
	}
	message := ""
	if s.api.GetErrorMessage != nil {
		message = windows.BytePtrToString(s.api.GetErrorMessage(status))
	}
	s.api.ReleaseStatus(status)
	return fmt.Errorf("infer: %s failed: %s", op, message)
}
