package algorithms

import (
	"container/heap"
	"fmt"
	"math"
	"sate/model"
	"slices"
)

// Config describes one SATDISSEM run. Times are in seconds and sizes in decimal MB.
type Config struct {
	ChunkCount      int
	ChunkSizeMB     float64
	StableThreshold float64
	StateInterval   float64
}

func DefaultConfig() Config {
	return Config{
		ChunkCount: 500, ChunkSizeMB: 10,
		StableThreshold: 300, StateInterval: 1,
	}
}

type Result struct {
	CompletionTime     float64
	MissingChunks      int
	TruncationMessages int
	WastedMB           float64
	Requests           int
}

type eventKind uint8

const (
	transferFinished eventKind = iota
	linkClosed
	linkOpened
	topologyUpdated
	messageArrived
	dispatch
)

type event struct {
	at     float64
	kind   eventKind
	order  uint64
	action func()
}

type eventQueue []event

func (q eventQueue) Len() int { return len(q) }
func (q eventQueue) Less(i, j int) bool {
	a, b := q[i], q[j]
	if a.at != b.at {
		return a.at < b.at
	}
	if a.kind != b.kind {
		return a.kind < b.kind
	}
	return a.order < b.order
}
func (q eventQueue) Swap(i, j int)   { q[i], q[j] = q[j], q[i] }
func (q *eventQueue) Push(value any) { *q = append(*q, value.(event)) }
func (q *eventQueue) Pop() any {
	last := len(*q) - 1
	value := (*q)[last]
	(*q)[last] = event{}
	*q = (*q)[:last]
	return value
}

type nodeState struct {
	node *model.SatelliteNode
	held bitmap

	neighborIDs []int
	active      map[int]*direction

	snapshot      bitmap
	snapshotCount int
	learned       map[int]observation
	stateRevision int
	lastBroadcast float64
	broadcastDue  bool

	incoming map[int]int // chunks with an accepted header and a transfer in progress
}

type observation struct {
	held  bitmap
	count int
}

type contact struct {
	window model.TimeInterval
	stable bool
	ground bool
	active bool
	dirs   [2]direction
}

type direction struct {
	link     *contact
	from, to int
	bw       float64
	reverse  *direction

	peer        bitmap // last bitmap from the remote endpoint, as observed here
	peerVersion int
	delivered   bitmap // chunks sent to completion on this direction
	rejected    bitmap // repeated chunk for which this link received a truncation
	published   int

	requestVersion int
	requests       []int

	busy    *transfer
	pending bool // awaiting a ground report or an opportunistic request
	queued  bool
}

type transfer struct {
	dir     *direction
	chunk   int
	start   float64
	claimed bool
}

type simulation struct {
	config Config
	states []nodeState
	events eventQueue
	order  uint64
	now    float64
	result Result
	sent   []int

	topologyChanged bool
	groups          [][]int
}

// Simulate advances through contact, control and data events in simulated time.
// The supplied holdings are updated only by completed transfers.
func Simulate(nodes []*model.SatelliteNode, config Config) (Result, error) {
	if config.ChunkCount <= 0 || !positive(config.ChunkSizeMB) ||
		!positive(config.StableThreshold) || !positive(config.StateInterval) {
		return Result{}, fmt.Errorf("chunk count, chunk size, stable threshold and state interval must be positive")
	}
	if len(nodes) < 2 {
		return Result{}, fmt.Errorf("at least one ground station and one satellite are required")
	}

	s := simulation{
		config: config, states: make([]nodeState, len(nodes)),
		sent: make([]int, config.ChunkCount),
	}
	for id, node := range nodes {
		if node == nil || node.ID != id {
			return Result{}, fmt.Errorf("node index %d must hold node ID %d", id, id)
		}
		st := &s.states[id]
		*st = nodeState{
			node: node, held: newBitmap(config.ChunkCount),
			active: make(map[int]*direction), learned: make(map[int]observation),
			incoming: make(map[int]int), snapshotCount: -1, lastBroadcast: math.Inf(-1),
		}
		for chunk := range node.Fragments {
			if chunk < 0 || chunk >= config.ChunkCount {
				return Result{}, fmt.Errorf("node %d has chunk %d outside the configured workload", id, chunk)
			}
			st.held.set(chunk)
		}
		if id != 0 {
			s.result.MissingChunks += config.ChunkCount - len(node.Fragments)
		}
	}

	if err := s.prepareContacts(); err != nil {
		return Result{}, err
	}
	for _, node := range nodes {
		if node.Fragments == nil {
			node.Fragments = make(map[int]struct{})
		}
	}
	for chunk := range config.ChunkCount {
		nodes[0].Fragments[chunk] = struct{}{}
		s.states[0].held.set(chunk)
	}
	for len(s.events) != 0 && s.result.MissingChunks != 0 {
		next := heap.Pop(&s.events).(event)
		s.now = next.at
		next.action()
	}
	if s.result.MissingChunks == 0 {
		// Any data still in flight at completion is redundant. Count only
		// the prefix sent by the time the last required chunk arrived.
		for _, st := range s.states {
			for _, peer := range st.neighborIDs {
				if d := st.active[peer]; d != nil && d.busy != nil {
					s.result.WastedMB += s.sentPrefix(d.busy)
				}
			}
		}
	}
	s.result.CompletionTime = s.now
	return s.result, nil
}

func positive(n float64) bool {
	return n > 0 && !math.IsInf(n, 0)
}

func (s *simulation) prepareContacts() error {
	for id, st := range s.states {
		for other := range st.node.DynamicNeighbors {
			if other < 0 || other >= len(s.states) || id == other {
				return fmt.Errorf("invalid contact %d-%d", id, other)
			}
		}
	}

	for id, st := range s.states {
		ids := make([]int, 0, len(st.node.DynamicNeighbors))
		for other := range st.node.DynamicNeighbors {
			ids = append(ids, other)
		}
		slices.Sort(ids)
		for _, other := range ids {
			windows := st.node.DynamicNeighbors[other]
			peer := s.states[other].node
			if other < id && len(peer.DynamicNeighbors[id]) > 0 {
				continue
			}
			if len(windows) == 0 {
				continue
			}
			bw := st.node.GetBandwidth(other)
			if !positive(bw) {
				bw = peer.GetBandwidth(id)
			}
			if !positive(bw) {
				return fmt.Errorf("contact %d-%d has no positive bandwidth", id, other)
			}
			windows = slices.Clone(windows)
			slices.SortFunc(windows, func(a, b model.TimeInterval) int {
				switch {
				case a.Start < b.Start:
					return -1
				case a.Start > b.Start:
					return 1
				default:
					return 0
				}
			})
			previousEnd := 0.0
			for _, window := range windows {
				if math.IsNaN(window.Start) || window.Start < previousEnd ||
					!positive(window.End) || window.End <= window.Start {
					return fmt.Errorf("contact %d-%d has an invalid or overlapping window [%g,%g)", id, other, window.Start, window.End)
				}
				previousEnd = window.End
				ground := id == 0 || other == 0
				link := &contact{
					window: window, ground: ground,
					stable: !ground && window.End-window.Start >= s.config.StableThreshold,
				}
				for i, endpoints := range [2][2]int{{id, other}, {other, id}} {
					link.dirs[i] = direction{
						link: link, from: endpoints[0], to: endpoints[1], bw: bw,
						reverse: &link.dirs[1-i], published: -1, requestVersion: -1,
					}
				}
				s.schedule(window.Start, linkOpened, func() { s.open(link) })
				s.schedule(window.End, linkClosed, func() { s.close(link) })
			}
			s.states[id].neighborIDs = append(s.states[id].neighborIDs, other)
			s.states[other].neighborIDs = append(s.states[other].neighborIDs, id)
		}
	}
	for i := range s.states {
		slices.Sort(s.states[i].neighborIDs)
	}
	return nil
}

func (s *simulation) schedule(at float64, kind eventKind, action func()) {
	s.order++
	heap.Push(&s.events, event{at: at, kind: kind, order: s.order, action: action})
}

func (s *simulation) open(link *contact) {
	link.active = true
	for i := range link.dirs {
		d := &link.dirs[i]
		s.states[d.from].active[d.to] = d
	}
	if link.stable {
		s.markTopologyChanged()
	}
	if link.ground {
		d := &link.dirs[0]
		if d.from != 0 {
			d = d.reverse
		}
		s.queue(d)
		return
	}
	for i := range link.dirs {
		d := &link.dirs[i]
		s.schedule(s.now, messageArrived, func() { s.publish(d) })
	}
}

func (s *simulation) close(link *contact) {
	link.active = false
	for i := range link.dirs {
		d := &link.dirs[i]
		delete(s.states[d.from].active, d.to)
		if d.busy != nil {
			s.release(d.busy)
		}
		if !link.ground {
			s.queueIncomingRequests(d.from)
		}
	}
	if link.stable {
		s.markTopologyChanged()
	}
}

func (s *simulation) queue(d *direction) {
	if d == nil || !d.link.active || d.queued || d.busy != nil || d.pending {
		return
	}
	d.queued = true
	s.schedule(s.now, dispatch, func() {
		d.queued = false
		if !d.link.active || d.busy != nil || d.pending || s.now >= d.link.window.End {
			return
		}
		switch {
		case d.link.ground:
			s.reportToGround(d)
		case d.link.stable:
			s.push(d)
		default:
			s.request(d)
		}
	})
}

func (s *simulation) push(d *direction) {
	if d.peer == nil {
		return
	}
	for chunk := range chunksMissingAt(s.config.ChunkCount, s.states[d.from].held, d.peer, d.delivered, d.rejected) {
		s.startTransfer(d, chunk)
		return
	}
}

func (s *simulation) request(d *direction) {
	source := d.reverse
	if source.peer == nil {
		return
	}
	receiver := &s.states[d.to]
	for {
		if len(d.requests) == 0 {
			if d.requestVersion == source.peerVersion {
				return
			}
			candidates := pushCandidates(s.config.ChunkCount, source.peer, receiver.held)
			if len(candidates) > 1 {
				neighbors := make([]bitmap, 0, len(receiver.active))
				for _, id := range receiver.neighborIDs {
					if link := receiver.active[id]; id != 0 && link != nil {
						if link.peer == nil {
							return // wait for LCG state when candidates need ranking
						}
						neighbors = append(neighbors, link.peer)
					}
				}
				rankByScarcity(candidates, s.config.ChunkCount, neighbors)
			}
			d.requests = candidates
			d.requestVersion = source.peerVersion
			if len(d.requests) == 0 {
				return
			}
		}
		chunk := d.requests[0]
		if receiver.held.has(chunk) || known(d.rejected, chunk) {
			d.requests = d.requests[1:]
			continue
		}

		arrival := s.now + d.link.window.PropagationDelay(s.now, false)
		if !s.fits(d, arrival) {
			// All chunks have the same size. Recheck this one if the link
			// stays open and new state arrives when the distance has changed.
			return
		}
		d.requests = d.requests[1:]
		s.result.Requests++
		d.pending = true
		s.schedule(arrival, messageArrived, func() {
			d.pending = false
			s.startTransfer(d, chunk)
		})
		return
	}
}

func known(bits bitmap, chunk int) bool {
	return bits != nil && bits.has(chunk)
}

func (s *simulation) fits(d *direction, start float64) bool {
	return d.link.active && start < d.link.window.End &&
		s.finishTime(d, start) <= d.link.window.End+1e-9
}

func (s *simulation) finishTime(d *direction, start float64) float64 {
	return start + d.link.window.PropagationDelay(start, d.link.ground) + s.config.ChunkSizeMB/d.bw
}

func (s *simulation) startTransfer(d *direction, chunk int) {
	if !s.fits(d, s.now) {
		return
	}
	if d.link.ground {
		s.sent[chunk]++
	}
	tx := &transfer{dir: d, chunk: chunk, start: s.now}
	d.busy = tx
	delay := d.link.window.PropagationDelay(s.now, d.link.ground)
	s.schedule(s.now+delay, messageArrived, func() { s.receiveHeader(tx) })
	finish := min(s.finishTime(d, s.now), d.link.window.End)
	s.schedule(finish, transferFinished, func() { s.deliver(tx) })
}

func (s *simulation) receiveHeader(tx *transfer) {
	d := tx.dir
	if d.busy != tx {
		return
	}
	rx := &s.states[d.to]
	if !d.link.ground && (rx.held.has(tx.chunk) || rx.incoming[tx.chunk] != 0) {
		s.result.TruncationMessages++
		arrival := s.now + d.link.window.PropagationDelay(s.now, false)
		if arrival <= d.link.window.End {
			s.schedule(arrival, messageArrived, func() {
				if d.busy != tx {
					return
				}
				s.result.WastedMB += s.sentPrefix(tx)
				if d.rejected == nil {
					d.rejected = newBitmap(s.config.ChunkCount)
				}
				d.rejected.set(tx.chunk)
				s.release(tx)
				s.queue(d)
			})
		}
		return
	}
	rx.incoming[tx.chunk]++
	tx.claimed = true
}

func (s *simulation) sentPrefix(tx *transfer) float64 {
	return min(s.config.ChunkSizeMB, (s.now-tx.start)*tx.dir.bw)
}

func (s *simulation) release(tx *transfer) {
	d := tx.dir
	if tx.claimed {
		incoming := s.states[d.to].incoming
		if incoming[tx.chunk] == 1 {
			delete(incoming, tx.chunk)
		} else {
			incoming[tx.chunk]--
		}
	}
	d.busy = nil
}

func (s *simulation) deliver(tx *transfer) {
	d := tx.dir
	if d.busy != tx {
		return
	}
	s.release(tx)
	rx := &s.states[d.to]
	if rx.held.has(tx.chunk) {
		s.result.WastedMB += s.config.ChunkSizeMB
	} else {
		rx.held.set(tx.chunk)
		rx.node.Fragments[tx.chunk] = struct{}{}
		rx.stateRevision++
		s.result.MissingChunks--
		s.queueBroadcast(d.to)
		s.queueAfterReceiving(d.to)
	}
	if !d.link.ground {
		if d.delivered == nil {
			d.delivered = newBitmap(s.config.ChunkCount)
		}
		d.delivered.set(tx.chunk)
	}
	s.queue(d)
}
