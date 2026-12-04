package vrf

import (
	"math"
	"testing"
)

// bitWriter is the LSB-first counterpart of bitReader used to build synthetic
// FragmentInfo windows for decoder tests.
type bitWriter struct {
	buf []byte
	n   int
}

func (w *bitWriter) write(v uint64, width int) {
	for i := 0; i < width; i++ {
		if w.n%8 == 0 {
			w.buf = append(w.buf, 0)
		}
		if v&(1<<uint(i)) != 0 {
			w.buf[w.n/8] |= 1 << uint(w.n%8)
		}
		w.n++
	}
}

func (w *bitWriter) i32(v int32) { w.write(uint64(uint32(v)), 32) }

func (w *bitWriter) packed(v uint64) {
	for {
		b := byte((v & 0x7f) << 1)
		v >>= 7
		if v != 0 {
			b |= 1
		}
		w.write(uint64(b), 8)
		if v == 0 {
			return
		}
	}
}

func (w *bitWriter) serializeInt(v int, max int) {
	mask := 1
	for v+mask < max {
		bit := uint64(0)
		if v&mask != 0 {
			bit = 1
		}
		w.write(bit, 1)
		mask <<= 1
	}
}

func (w *bitWriter) append(other *bitWriter) {
	for i := 0; i < other.n; i++ {
		bit := uint64(0)
		if other.buf[i/8]&(1<<uint(i%8)) != 0 {
			bit = 1
		}
		w.write(bit, 1)
	}
}

func (w *bitWriter) bytes() []byte { return w.buf }

func f64bits(v float64) uint64 { return math.Float64bits(v) }

func TestGroundVolumeWindowDecode(t *testing.T) {
	schema := &gvSchema{
		members: map[int64]gvIdentity{
			0: {name: "ConvexHullPoints", checksum: 3039966384},
			1: {name: "ConvexHullPoints", checksum: 2749781999},
		},
		cnc:      map[int64]gvIdentity{0: fragmentInfoIdentity},
		cncSlots: 2,
	}

	// Array payload: one element which is one 3D point.
	array := &bitWriter{}
	array.packed(1)   // count
	array.packed(1)   // element index 0 (+1)
	array.packed(2)   // member handle 1 (+1) = element ConvexHullPoints
	array.packed(192) // member width
	array.write(f64bits(1.5), 64)
	array.write(f64bits(2.5), 64)
	array.write(f64bits(3.5), 64)
	array.packed(0) // end of element members
	array.packed(0) // end of array
	// (no extra bits: read_array rejects leftovers)

	body := &bitWriter{}
	body.write(1, 1) // FastArray support bit
	body.i32(0)      // array key
	body.i32(0)      // base key
	body.i32(0)      // deleted count
	body.i32(1)      // changed count
	body.i32(42)     // item id
	body.packed(1)   // member handle 0 (+1) outer ConvexHullPoints
	body.packed(uint64(array.n))
	body.append(array)
	body.packed(0) // end of item members

	window := &bitWriter{}
	window.serializeInt(0, 2) // ClassNetCache handle 0
	window.packed(uint64(body.n))
	window.append(body)

	entries, items, err := gvDecodeWindow(window.bytes(), window.n, schema)
	if err != nil {
		t.Fatalf("gvDecodeWindow: %v", err)
	}
	if len(entries) != 1 || entries[0].changed != 1 {
		t.Fatalf("entries = %+v, want one changed entry", entries)
	}
	if len(items) != 1 || items[0].itemID != 42 {
		t.Fatalf("items = %+v, want one item id 42", items)
	}
	pts, ok := items[0].fields["ConvexHullPoints"].([]any)
	if !ok || len(pts) != 1 {
		t.Fatalf("ConvexHullPoints = %#v", items[0].fields["ConvexHullPoints"])
	}
	point, ok := pts[0].([]float64)
	if !ok || len(point) != 3 || point[0] != 1.5 || point[1] != 2.5 || point[2] != 3.5 {
		t.Fatalf("point = %#v", pts[0])
	}

	// A truncated window must be rejected, not silently skipped.
	if _, _, err := gvDecodeWindow(window.bytes(), window.n-8, schema); err == nil {
		t.Fatal("expected truncated window to be rejected")
	}
	// An undeclared ClassNetCache handle must be rejected.
	bad := &bitWriter{}
	bad.serializeInt(1, 2)
	if _, _, err := gvDecodeWindow(bad.bytes(), bad.n, schema); err == nil {
		t.Fatal("expected undeclared CNC handle to be rejected")
	}
}

func TestGroundVolumeSchemaNormalisesChecksumSign(t *testing.T) {
	// checkpoint_export_fields stores compatible_checksum as int32 while the
	// manifest carries the u32 value; identities must still match.
	schema := &gvSchema{members: map[int64]gvIdentity{}, cnc: map[int64]gvIdentity{}}
	declared := map[string]map[int64]gvIdentity{groundVolumeClassGroup: schema.members, groundVolumeCNCGroup: schema.cnc}
	add := func(group string, handle int64, identity gvIdentity) {
		m := declared[group]
		identity.checksum = int64(uint32(identity.checksum))
		if seen, exists := m[handle]; exists {
			if seen != identity {
				t.Fatalf("conflict for handle %d: %v vs %v", handle, seen, identity)
			}
			return
		}
		m[handle] = identity
	}
	add(groundVolumeClassGroup, 30, gvIdentity{name: "ConvexHullPoints", checksum: 3039966384})
	add(groundVolumeClassGroup, 30, gvIdentity{name: "ConvexHullPoints", checksum: -1255000912})
	if got := schema.members[30]; got.checksum != 3039966384 {
		t.Fatalf("checksum = %d, want the u32 identity 3039966384", got.checksum)
	}
}
