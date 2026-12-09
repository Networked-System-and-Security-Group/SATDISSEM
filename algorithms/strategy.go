package algorithms

import (
	"iter"
	"math/bits"
	"slices"
	"sort"
)

type bitmap []uint64

func newBitmap(chunks int) bitmap {
	return make(bitmap, (chunks+63)/64)
}

func (b bitmap) has(chunk int) bool {
	return chunk >= 0 && chunk/64 < len(b) && b[chunk/64]&(uint64(1)<<uint(chunk%64)) != 0
}

func (b bitmap) set(chunk int) {
	b[chunk/64] |= uint64(1) << uint(chunk%64)
}

func (b bitmap) clone() bitmap {
	return slices.Clone(b)
}

type wasgReport struct {
	visiting bitmap
	size     int
	copies   []int
}

// buildWASGReport aggregates a complete set of member holdings at the visitor.
func buildWASGReport(chunks int, visiting bitmap, groupSize int, group map[int]bitmap) *wasgReport {
	if groupSize <= 0 || len(group) != groupSize {
		return nil
	}
	copies := make([]int, chunks)
	for _, holding := range group {
		if holding == nil {
			return nil
		}
		for chunk := range chunksMissingAt(chunks, holding, nil) {
			copies[chunk]++
		}
	}
	return &wasgReport{visiting: visiting.clone(), size: groupSize, copies: copies}
}

// selectInjection uses the visiting satellite's aggregated report and the
// station's send history to choose between group seeding and patching.
func selectInjection(report *wasgReport, sent []int) (int, bool) {
	if report == nil {
		return -1, false
	}
	seedChunk, patchChunk := -1, -1
	bestDemand := -1
	for chunk, copies := range report.copies {
		if report.visiting.has(chunk) {
			continue
		}
		if copies == 0 {
			if seedChunk < 0 || sent[chunk] < sent[seedChunk] {
				seedChunk = chunk
			}
			continue
		}
		demand := report.size - copies
		if patchChunk < 0 || demand > bestDemand || (demand == bestDemand && sent[chunk] < sent[patchChunk]) {
			patchChunk = chunk
			bestDemand = demand
		}
	}
	if seedChunk >= 0 {
		return seedChunk, true
	}
	return patchChunk, patchChunk >= 0
}

// pushCandidates returns the chunks the sender has and the receiver lacks.
func pushCandidates(chunks int, holding, remote bitmap) []int {
	return slices.Collect(chunksMissingAt(chunks, holding, remote))
}

func chunksMissingAt(chunks int, holding bitmap, known ...bitmap) iter.Seq[int] {
	return func(yield func(int) bool) {
		for index, word := range holding {
			for _, copies := range known {
				if index < len(copies) {
					word &^= copies[index]
				}
			}
			for word != 0 {
				chunk := index*64 + bits.TrailingZeros64(word)
				if chunk >= chunks || !yield(chunk) {
					return
				}
				word &= word - 1
			}
		}
	}
}

// rankByScarcity ranks useful chunks by the receiving satellite's LCG.
func rankByScarcity(candidates []int, chunks int, neighbors []bitmap) {
	scarcity := make([]int, chunks)
	for _, chunk := range candidates {
		for _, holding := range neighbors {
			if holding != nil && !holding.has(chunk) {
				scarcity[chunk]++
			}
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		left, right := candidates[i], candidates[j]
		if scarcity[left] != scarcity[right] {
			return scarcity[left] > scarcity[right]
		}
		return left < right
	})
}
