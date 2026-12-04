package vrf

import (
	"encoding/binary"
	"math"
)

// decodeRepMovementBits ports vlrr's _decode_rep_movement_bits: vrfkit leaves
// some ability actors' FRepMovement untyped, so the raw payload is decoded here
// (location + yaw) to keep their tracks.
func decodeRepMovementBits(raw []byte, bitCount int, isPawn bool) (x, y, z, yaw float64, ok bool) {
	bits, valid := newBitReader(raw, bitCount)
	if !valid || bitCount <= 0 {
		return 0, 0, 0, 0, false
	}
	readQVec := func(scale float64) ([]float64, bool) {
		info, err := bits.serializeInt(128)
		if err != nil {
			return nil, false
		}
		cbits := int(info & 63)
		extra := int(info >> 6)
		if cbits > 0 {
			sign := int64(1) << uint(cbits-1)
			vals := make([]float64, 3)
			for i := range vals {
				v, err := bits.read(cbits)
				if err != nil {
					return nil, false
				}
				sv := int64(v)
				if sv&sign != 0 {
					sv -= sign << 1
				}
				vals[i] = float64(sv)
			}
			div := 1.0
			if extra > 0 {
				div = scale
			}
			for i := range vals {
				vals[i] /= div
			}
			return vals, true
		}
		if extra == 0 {
			sub, err := bits.take(96)
			if err != nil {
				return nil, false
			}
			out := make([]float64, 3)
			for i := 0; i < 3; i++ {
				v, err := sub.read(32)
				if err != nil {
					return nil, false
				}
				out[i] = float64(math.Float32frombits(uint32(v)))
			}
			return out, true
		}
		sub, err := bits.take(192)
		if err != nil {
			return nil, false
		}
		out := make([]float64, 3)
		for i := 0; i < 3; i++ {
			v, err := sub.read(64)
			if err != nil {
				return nil, false
			}
			var buf [8]byte
			binary.LittleEndian.PutUint64(buf[:], v)
			out[i] = math.Float64frombits(binary.LittleEndian.Uint64(buf[:]))
		}
		return out, true
	}
	readYaw := func(width int) (float64, bool) {
		scale := 360.0 / float64(int64(1)<<uint(width))
		var yawVal float64
		for i := 0; i < 3; i++ {
			set, err := bits.read(1)
			if err != nil {
				return 0, false
			}
			var v float64
			if set != 0 {
				raw, err := bits.read(width)
				if err != nil {
					return 0, false
				}
				v = float64(raw) * scale
			}
			if i == 1 {
				yawVal = v
			}
		}
		return yawVal, true
	}
	// simulated physics sleep, rep physics, server frame, server handle
	if _, err := bits.read(1); err != nil {
		return 0, 0, 0, 0, false
	}
	repPhys, err := bits.read(1)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	if _, err := bits.read(1); err != nil {
		return 0, 0, 0, 0, false
	}
	if _, err := bits.read(1); err != nil {
		return 0, 0, 0, 0, false
	}
	scale := 1.0
	yawWidth := 8
	if isPawn {
		scale = 100.0
		yawWidth = 16
	}
	loc, ok := readQVec(scale)
	if !ok {
		return 0, 0, 0, 0, false
	}
	yawVal, ok := readYaw(yawWidth)
	if !ok {
		return 0, 0, 0, 0, false
	}
	if _, ok := readQVec(1); !ok {
		return 0, 0, 0, 0, false
	}
	if repPhys != 0 {
		if _, ok := readQVec(1); !ok {
			return 0, 0, 0, 0, false
		}
	}
	for _, v := range loc {
		if !isFinite(v) || math.Abs(v) > 1e6 {
			return 0, 0, 0, 0, false
		}
	}
	if !isFinite(yawVal) || math.Abs(yawVal) > 1e6 {
		return 0, 0, 0, 0, false
	}
	return loc[0], loc[1], loc[2], yawVal, true
}
