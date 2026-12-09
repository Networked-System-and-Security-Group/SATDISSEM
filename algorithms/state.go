package algorithms

import (
	"math/bits"
	"slices"
)

func (s *simulation) observe(id int) observation {
	st := &s.states[id]
	count := len(st.node.Fragments)
	if count != st.snapshotCount {
		st.snapshot = st.held.clone()
		st.snapshotCount = count
	}
	return observation{held: st.snapshot, count: count}
}

func (s *simulation) queueBroadcast(id int) {
	st := &s.states[id]
	if st.broadcastDue {
		return
	}
	at := max(s.now, st.lastBroadcast+s.config.StateInterval)
	for _, d := range st.active {
		if !d.link.ground && at < d.link.window.End {
			st.broadcastDue = true
			s.schedule(at, messageArrived, func() {
				st.broadcastDue = false
				for _, peer := range st.neighborIDs {
					if d := st.active[peer]; d != nil && !d.link.ground {
						s.publish(d)
					}
				}
			})
			return
		}
	}
}

// Stable links carry merged WASG state as well as the sender's holding bitmap.
// Opportunistic links carry only the bitmap. Reports are immutable in flight.
func (s *simulation) publish(d *direction) {
	if !d.link.active {
		return
	}
	st := &s.states[d.from]
	revision := len(st.node.Fragments)
	if d.link.stable {
		revision = st.stateRevision
	}
	if revision == d.published {
		return
	}
	own := s.observe(d.from)
	var merged map[int]observation
	if d.link.stable {
		merged = make(map[int]observation)
		for _, member := range s.group(d.from) {
			if learned, ok := st.learned[member]; ok {
				merged[member] = learned
			}
		}
	}
	bitmapBytes := (s.config.ChunkCount + 7) / 8
	payloadBytes := bitmapBytes * (1 + len(merged))
	arrival := s.metadataArrival(d, payloadBytes)
	if arrival >= d.link.window.End {
		return
	}
	d.published = revision
	st.lastBroadcast = s.now
	s.schedule(arrival, messageArrived, func() {
		if !d.link.active {
			return
		}
		d.reverse.peer = own.held
		d.reverse.peerVersion = own.count
		if d.link.stable {
			s.merge(d.to, d.from, own, merged)
			s.queue(d.reverse)
		}
		s.queueIncomingRequests(d.to)
	})
}

func (s *simulation) merge(receiver, sender int, direct observation, merged map[int]observation) {
	st := &s.states[receiver]
	changed := remember(st, sender, direct)
	for id, state := range merged {
		if id != receiver && remember(st, id, state) {
			changed = true
		}
	}
	if changed {
		st.stateRevision++
		s.queueBroadcast(receiver)
		s.queueGroundReport(receiver)
	}
}

func remember(st *nodeState, id int, state observation) bool {
	old, ok := st.learned[id]
	if ok && old.count >= state.count {
		return false
	}
	st.learned[id] = state
	return true
}

func (s *simulation) queueAfterReceiving(id int) {
	st := &s.states[id]
	for _, other := range st.neighborIDs {
		d := st.active[other]
		if d == nil {
			continue
		}
		switch {
		case d.link.ground:
			s.queue(d.reverse)
		case d.link.stable:
			s.queue(d)
		default:
			s.queue(d.reverse)
		}
	}
}

func (s *simulation) queueIncomingRequests(id int) {
	for _, other := range s.states[id].neighborIDs {
		if d := s.states[id].active[other]; d != nil && !d.link.stable && !d.link.ground {
			s.queue(d.reverse)
		}
	}
}

func (s *simulation) queueGroundReport(id int) {
	if d := s.states[id].active[0]; d != nil {
		s.queue(d.reverse)
	}
}

func (s *simulation) queueGroundReports() {
	for _, receiver := range s.states[0].neighborIDs {
		s.queue(s.states[0].active[receiver])
	}
}

func (s *simulation) metadataArrival(d *direction, bytes int) float64 {
	return s.now + d.link.window.PropagationDelay(s.now, d.link.ground) + float64(bytes)/(d.bw*1e6)
}

func (s *simulation) reportToGround(d *direction) {
	visitor := &s.states[d.to]
	if len(visitor.node.Fragments) == s.config.ChunkCount || !s.fits(d, s.now) {
		return
	}
	members := s.group(d.to)
	visiting := s.observe(d.to).held
	holdings := make(map[int]bitmap, len(members))
	for _, member := range members {
		if member == d.to {
			holdings[member] = visiting
		} else if report, ok := visitor.learned[member]; ok {
			holdings[member] = report.held
		}
	}
	report := buildWASGReport(s.config.ChunkCount, visiting, len(members), holdings)
	if report == nil {
		return // the visitor has yet to receive the current WASG's state
	}

	// The report carries the visitor's bitmap and one replica count per chunk.
	reportBytes := (s.config.ChunkCount*(1+bits.Len(uint(len(members)))) + 7) / 8
	arrival := s.metadataArrival(d.reverse, reportBytes)
	if !s.fits(d, arrival) {
		return
	}
	d.pending = true
	s.schedule(arrival, messageArrived, func() {
		d.pending = false
		if chunk, ok := selectInjection(report, s.sent); ok {
			s.startTransfer(d, chunk)
		}
	})
}

func (s *simulation) markTopologyChanged() {
	if s.topologyChanged {
		return
	}
	s.topologyChanged = true
	s.schedule(s.now, topologyUpdated, s.refreshGroups)
}

// WASGs follow the stable ISLs that are active at the current simulated time.
func (s *simulation) refreshGroups() {
	s.topologyChanged = false
	previous := s.groups
	groups := make([][]int, len(s.states))
	for i := 1; i < len(s.states); i++ {
		if groups[i] != nil {
			continue
		}
		members := []int{i}
		groups[i] = members
		for j := 0; j < len(members); j++ {
			st := &s.states[members[j]]
			for _, peer := range st.neighborIDs {
				d := st.active[peer]
				if d != nil && d.link.stable && groups[peer] == nil {
					members = append(members, peer)
					groups[peer] = members
				}
			}
		}
		slices.Sort(members)
		for _, member := range members {
			groups[member] = members
		}
	}
	s.groups = groups

	// A returning member's cached state may need forwarding even when the
	// holdings themselves have not changed.
	if previous != nil {
		for id := 1; id < len(groups); id++ {
			if !slices.Equal(previous[id], groups[id]) {
				s.states[id].stateRevision++
				s.queueBroadcast(id)
			}
		}
	}
	s.queueGroundReports()
}

func (s *simulation) group(id int) []int {
	if s.groups == nil {
		return []int{id}
	}
	return s.groups[id]
}
