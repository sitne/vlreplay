package rectify

import "math"

type ColorFit struct {
	GainR, GainG, GainB float64
	BiasR, BiasG, BiasB float64
}

func IdentityColorFit() ColorFit {
	return ColorFit{GainR: 1, GainG: 1, GainB: 1}
}

func (c ColorFit) Valid() bool {
	return isFinite(c.GainR) && isFinite(c.GainG) && isFinite(c.GainB) &&
		isFinite(c.BiasR) && isFinite(c.BiasG) && isFinite(c.BiasB) &&
		c.GainR > 0 && c.GainG > 0 && c.GainB > 0
}

func (c ColorFit) Apply(r, g, b float64) (float64, float64, float64) {
	return clamp01(c.GainR*r + c.BiasR), clamp01(c.GainG*g + c.BiasG), clamp01(c.GainB*b + c.BiasB)
}

func (c ColorFit) ApplyInverse(r, g, b float64) (float64, float64, float64) {
	inv := func(v, gain, bias float64) float64 {
		if !isFinite(gain) || gain <= 1e-9 {
			return clamp01(v)
		}
		return clamp01((v - bias) / gain)
	}
	return inv(r, c.GainR, c.BiasR), inv(g, c.GainG, c.BiasG), inv(b, c.GainB, c.BiasB)
}

type ColorFitOptions struct {
	MinAlpha   float32
	HuberDelta float64
	Iterations int
	RegLambda  float64
	MinGain    float64
	MaxGain    float64
	MaxBiasAbs float64
}

func defaultColorFitOptions() ColorFitOptions {
	return ColorFitOptions{MinAlpha: 0.5, HuberDelta: 0.08, Iterations: 5, RegLambda: 1e-2, MinGain: 0.25, MaxGain: 4.0, MaxBiasAbs: 0.5}
}

func (o ColorFitOptions) withDefaults() ColorFitOptions {
	d := defaultColorFitOptions()
	if o.MinAlpha <= 0 {
		o.MinAlpha = d.MinAlpha
	}
	if o.HuberDelta <= 0 {
		o.HuberDelta = d.HuberDelta
	}
	if o.Iterations <= 0 {
		o.Iterations = d.Iterations
	}
	if o.RegLambda <= 0 {
		o.RegLambda = d.RegLambda
	}
	if o.MinGain <= 0 {
		o.MinGain = d.MinGain
	}
	if o.MaxGain <= o.MinGain {
		o.MaxGain = d.MaxGain
	}
	if o.MaxBiasAbs <= 0 {
		o.MaxBiasAbs = d.MaxBiasAbs
	}
	return o
}

func fitColorPlanes(cleanRGB, obsRGB []float64, alpha []float32, opts ColorFitOptions) ColorFit {
	opts = opts.withDefaults()
	n := len(alpha)
	if n == 0 || len(cleanRGB) < 3*n || len(obsRGB) < 3*n {
		return IdentityColorFit()
	}
	gR, bR := fitChannelRobust(cleanRGB, obsRGB, alpha, 0, opts)
	gG, bG := fitChannelRobust(cleanRGB, obsRGB, alpha, 1, opts)
	gB, bB := fitChannelRobust(cleanRGB, obsRGB, alpha, 2, opts)
	fit := ColorFit{GainR: gR, GainG: gG, GainB: gB, BiasR: bR, BiasG: bG, BiasB: bB}
	if !fit.Valid() {
		return IdentityColorFit()
	}
	return fit
}

func fitChannelRobust(cleanRGB, obsRGB []float64, alpha []float32, ch int, opts ColorFitOptions) (float64, float64) {
	gain, bias := 1.0, 0.0
	n := len(alpha)
	validCount := 0
	for i := 0; i < n; i++ {
		if alpha[i] >= opts.MinAlpha {
			validCount++
		}
	}
	if validCount < 8 {
		return 1.0, 0.0
	}
	lambda := opts.RegLambda * float64(validCount)
	for iter := 0; iter < opts.Iterations; iter++ {
		var sw, sxx, sx, sy, sxy float64
		for i := 0; i < n; i++ {
			a := alpha[i]
			if a < opts.MinAlpha {
				continue
			}
			idx := 3*i + ch
			x, y := cleanRGB[idx], obsRGB[idx]
			w := float64(a)
			if iter > 0 {
				if r := math.Abs(gain*x + bias - y); r > opts.HuberDelta {
					w *= opts.HuberDelta / r
				}
			}
			sw += w
			sx += w * x
			sy += w * y
			sxx += w * x * x
			sxy += w * x * y
		}
		a00, a01, a11 := sxx+lambda, sx, sw+lambda
		rhs0, rhs1 := sxy+lambda, sy
		det := a00*a11 - a01*a01
		if !isFinite(det) || math.Abs(det) < 1e-12 {
			return 1.0, 0.0
		}
		nextGain := (a11*rhs0 - a01*rhs1) / det
		nextBias := (-a01*rhs0 + a00*rhs1) / det
		if !isFinite(nextGain) || !isFinite(nextBias) {
			return 1.0, 0.0
		}
		gain = clamp(nextGain, opts.MinGain, opts.MaxGain)
		bias = clamp(nextBias, -opts.MaxBiasAbs, opts.MaxBiasAbs)
	}
	return gain, bias
}

func isFinite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
func clamp01(v float64) float64 { return clamp(v, 0, 1) }
