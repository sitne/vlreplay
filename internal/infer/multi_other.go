//go:build !windows

package infer

// RunMulti always returns ErrUnsupported outside Windows.
func (s *Session) RunMulti(input []float32, shape []int64, outputNames []string) (map[string][]float32, map[string][]int64, error) {
	return nil, nil, ErrUnsupported
}
