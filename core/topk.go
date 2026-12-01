package core

// topK keeps the k best results seen so far without sorting all of them.
// It is a max-heap by rank, so the worst kept result is at h[0].
type topK struct {
	k int
	h []Result
}

// newTopK expects at most n results, so a huge k does not allocate a huge heap.
func newTopK(k, n int) topK {
	return topK{k: k, h: make([]Result, 0, min(k, n))}
}

// ranksAfter reports whether a comes after b in the results: farther, or as close with a larger ID.
func ranksAfter(a, b Result) bool {
	if a.Distance != b.Distance {
		return a.Distance > b.Distance
	}
	return a.ID > b.ID
}

func (t *topK) add(r Result) {
	if len(t.h) < t.k {
		t.h = append(t.h, r)
		t.up(len(t.h) - 1)
	} else if ranksAfter(t.h[0], r) {
		t.h[0] = r
		t.down(0, len(t.h))
	}
}

// sorted returns the kept results from best to worst. The heap is not usable afterwards.
func (t *topK) sorted() []Result {
	// Heapsort: move the worst to the end and shrink the heap.
	for end := len(t.h) - 1; end > 0; end-- {
		t.h[0], t.h[end] = t.h[end], t.h[0]
		t.down(0, end)
	}
	return t.h
}

func (t *topK) up(i int) {
	for i > 0 {
		parent := (i - 1) / 2
		if !ranksAfter(t.h[i], t.h[parent]) {
			return
		}
		t.h[i], t.h[parent] = t.h[parent], t.h[i]
		i = parent
	}
}

// down sifts h[i] down within h[:n].
func (t *topK) down(i, n int) {
	for {
		worst := i
		if l := 2*i + 1; l < n && ranksAfter(t.h[l], t.h[worst]) {
			worst = l
		}
		if r := 2*i + 2; r < n && ranksAfter(t.h[r], t.h[worst]) {
			worst = r
		}
		if worst == i {
			return
		}
		t.h[i], t.h[worst] = t.h[worst], t.h[i]
		i = worst
	}
}
