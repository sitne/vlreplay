package rounds

// voter confirms one HUD field from a short window of consecutive observed
// samples.
//
// A value is adopted only when it is the most frequent value in the window and
// is also the latest sample. That rule rejects a one-sample misread: in a
// three-sample window the two true readings outnumber the misread, and the
// latest sample belongs to the majority. Ties go to the value seen most
// recently, which keeps a countdown moving when the timer changes faster than
// the window can repeat a value. A value must appear at least twice, so a
// window of entirely distinct values never confirms anything.
//
// Confirmation is intentionally based on agreement between values, not on an
// OCR confidence, and the voter does not interpolate a value that was never
// read.
type voter[T comparable] struct {
	window  int
	samples []voterSample[T]
	value   T
	has     bool
}

type voterSample[T comparable] struct {
	tMs   int64
	value T
}

// voteUpdate is the result of feeding one sample to a voter.
type voteUpdate[T comparable] struct {
	// Value is the confirmed value. It is meaningful only when Confirmed is
	// true.
	Value T
	// Confirmed reports that the window confirmed a value for this sample.
	Confirmed bool
	// Initial reports that this is the first confirmed value. There is no
	// previous value, so Changed is false.
	Initial bool
	// Changed reports that Value differs from the previously confirmed value.
	Changed bool
	// AtMs is the timestamp of the first sample in the contiguous run of Value
	// that ends at the latest sample. A call that only holds the previous
	// value reports 0.
	AtMs int64
}

func newVoter[T comparable](window int) *voter[T] {
	return &voter[T]{window: window}
}

// add feeds one observed sample and returns the confirmation state.
func (v *voter[T]) add(tMs int64, value T) voteUpdate[T] {
	v.samples = append(v.samples, voterSample[T]{tMs: tMs, value: value})
	if len(v.samples) > v.window {
		v.samples = v.samples[len(v.samples)-v.window:]
	}

	counts := make(map[T]int, len(v.samples))
	latest := make(map[T]int64, len(v.samples))
	for _, sample := range v.samples {
		counts[sample.value]++
		latest[sample.value] = sample.tMs
	}

	// Select the mode, breaking a tie in favour of the value seen most
	// recently. Among exact ties (same count and same latest timestamp) the
	// earliest value in the window wins, so the result is deterministic.
	chosen := v.samples[0].value
	chosenCount := counts[chosen]
	chosenLatest := latest[chosen]
	for _, sample := range v.samples[1:] {
		count := counts[sample.value]
		if count > chosenCount || (count == chosenCount && latest[sample.value] > chosenLatest) {
			chosen = sample.value
			chosenCount = count
			chosenLatest = latest[sample.value]
		}
	}
	if chosenCount < 2 {
		return voteUpdate[T]{}
	}

	last := v.samples[len(v.samples)-1]
	if last.value != chosen {
		return voteUpdate[T]{}
	}

	// Backdate the confirmation to the first sample of the run that ends at
	// the latest sample. This keeps a boundary at the frame where the value
	// actually changed instead of one or two samples later.
	atMs := last.tMs
	for i := len(v.samples) - 1; i >= 0; i-- {
		if v.samples[i].value != chosen {
			break
		}
		atMs = v.samples[i].tMs
	}

	if !v.has {
		v.has = true
		v.value = chosen
		return voteUpdate[T]{Value: chosen, Confirmed: true, Initial: true, AtMs: atMs}
	}
	if chosen == v.value {
		return voteUpdate[T]{Value: chosen, Confirmed: true, AtMs: atMs}
	}
	v.value = chosen
	return voteUpdate[T]{Value: chosen, Confirmed: true, Changed: true, AtMs: atMs}
}
