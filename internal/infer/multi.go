//go:build windows

package infer

import (
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RunMulti feeds input as a float32 tensor with shape and returns all requested
// float32 output tensors keyed by name.
func (s *Session) RunMulti(input []float32, shape []int64, outputNames []string) (map[string][]float32, map[string][]int64, error) {
	if len(shape) == 0 {
		return nil, nil, fmt.Errorf("infer: input shape is empty")
	}
	if len(outputNames) == 0 {
		return nil, nil, fmt.Errorf("infer: outputNames is empty")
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
	outNamePtrs := make([]*byte, len(outputNames))
	for i, name := range outputNames {
		p, err := windows.BytePtrFromString(name)
		if err != nil {
			return nil, nil, fmt.Errorf("infer: encode output name %q: %w", name, err)
		}
		outNamePtrs[i] = p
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
	outValues := make([]unsafe.Pointer, len(outputNames))
	status := s.api.Run(
		s.session,
		nil,
		&inputName,
		&inputs[0],
		1,
		&outNamePtrs[0],
		uintptr(len(outNamePtrs)),
		&outValues[0],
	)
	runtime.KeepAlive(input)
	runtime.KeepAlive(inputs)
	runtime.KeepAlive(shape)
	runtime.KeepAlive(inputName)
	runtime.KeepAlive(outNamePtrs)
	if err := s.checkStatus("Run", status); err != nil {
		return nil, nil, err
	}
	defer func() {
		for _, v := range outValues {
			if v != nil {
				s.api.ReleaseValue(v)
			}
		}
	}()

	outputs := make(map[string][]float32, len(outputNames))
	shapes := make(map[string][]int64, len(outputNames))
	for i, name := range outputNames {
		val := outValues[i]
		if val == nil {
			return nil, nil, fmt.Errorf("infer: output %q returned null tensor", name)
		}
		var info unsafe.Pointer
		if err := s.checkStatus("GetTensorTypeAndShape", s.api.GetTensorTypeAndShape(val, &info)); err != nil {
			return nil, nil, err
		}
		var elemType int32
		if err := s.checkStatus("GetTensorElementType", s.api.GetTensorElementType(info, &elemType)); err != nil {
			s.api.ReleaseTensorTypeAndShapeInfo(info)
			return nil, nil, err
		}
		if elemType != onnxTensorElementFloat {
			s.api.ReleaseTensorTypeAndShapeInfo(info)
			return nil, nil, fmt.Errorf("infer: output %q tensor is %d, want float32 (%d)", name, elemType, onnxTensorElementFloat)
		}
		var dimsCount uintptr
		if err := s.checkStatus("GetDimensionsCount", s.api.GetDimensionsCount(info, &dimsCount)); err != nil {
			s.api.ReleaseTensorTypeAndShapeInfo(info)
			return nil, nil, err
		}
		if dimsCount > 32 {
			s.api.ReleaseTensorTypeAndShapeInfo(info)
			return nil, nil, fmt.Errorf("infer: output %q has %d dimensions", name, dimsCount)
		}
		dims := make([]int64, int(dimsCount))
		if dimsCount > 0 {
			if err := s.checkStatus("GetDimensions", s.api.GetDimensions(info, &dims[0], dimsCount)); err != nil {
				s.api.ReleaseTensorTypeAndShapeInfo(info)
				return nil, nil, err
			}
		}
		var count uintptr
		if err := s.checkStatus("GetTensorShapeElementCount", s.api.GetTensorShapeElementCount(info, &count)); err != nil {
			s.api.ReleaseTensorTypeAndShapeInfo(info)
			return nil, nil, err
		}
		s.api.ReleaseTensorTypeAndShapeInfo(info)
		if count > maxTensorElements {
			return nil, nil, fmt.Errorf("infer: output %q has %d elements; refusing to allocate", name, count)
		}
		if count == 0 {
			outputs[name] = []float32{}
			shapes[name] = dims
			continue
		}
		var outData unsafe.Pointer
		if err := s.checkStatus("GetTensorMutableData", s.api.GetTensorMutableData(val, &outData)); err != nil {
			return nil, nil, err
		}
		if outData == nil {
			return nil, nil, fmt.Errorf("infer: output %q has no data pointer", name)
		}
		buf := make([]float32, int(count))
		copy(buf, unsafe.Slice((*float32)(outData), int(count)))
		outputs[name] = buf
		shapes[name] = dims
	}
	return outputs, shapes, nil
}
