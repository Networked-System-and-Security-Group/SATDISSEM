package model

import "sort"

type RangeSample struct {
	Time       float64 // Seconds from the start of the contact schedule.
	DistanceKM float64
}

type TimeInterval struct {
	Start        float64
	End          float64
	RangeSamples []RangeSample // Ordered by time.
}

func (iv TimeInterval) PropagationDelay(at float64, ground bool) float64 {
	const lightSpeedKMPerSecond = 299792.458
	if len(iv.RangeSamples) == 0 {
		if ground {
			return 0.01
		}
		return 0.002
	}

	samples := iv.RangeSamples
	right := sort.Search(len(samples), func(i int) bool {
		return samples[i].Time >= at
	})
	if right == 0 {
		return samples[0].DistanceKM / lightSpeedKMPerSecond
	}
	if right == len(samples) {
		return samples[len(samples)-1].DistanceKM / lightSpeedKMPerSecond
	}

	before, after := samples[right-1], samples[right]
	fraction := (at - before.Time) / (after.Time - before.Time)
	distance := before.DistanceKM + fraction*(after.DistanceKM-before.DistanceKM)
	return distance / lightSpeedKMPerSecond
}

type SatelliteNode struct {
	ID               int
	Fragments        map[int]struct{}
	DynamicNeighbors map[int][]TimeInterval
	Bandwidths       map[int]float64
}

func NewSatelliteNode(id int) *SatelliteNode {
	return &SatelliteNode{
		ID:               id,
		Fragments:        make(map[int]struct{}),
		DynamicNeighbors: make(map[int][]TimeInterval),
		Bandwidths:       make(map[int]float64),
	}
}

func (s *SatelliteNode) IsConnected(otherID int, currentTime float64) bool {
	intervals := s.DynamicNeighbors[otherID]
	for _, iv := range intervals {
		if iv.Start <= currentTime && currentTime < iv.End {
			return true
		}
	}
	return false
}

func (s *SatelliteNode) GetBandwidth(otherID int) float64 {
	if bw, ok := s.Bandwidths[otherID]; ok {
		return bw
	}
	return 0.0
}

func FragmentList(fragments map[int]struct{}) []int {
	keys := make([]int, 0, len(fragments))
	for k := range fragments {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	return keys
}

func FragmentDiff(a, b map[int]struct{}) map[int]struct{} {
	diff := make(map[int]struct{})
	for k := range a {
		if _, exists := b[k]; !exists {
			diff[k] = struct{}{}
		}
	}
	return diff
}
