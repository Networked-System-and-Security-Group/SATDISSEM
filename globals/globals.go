package globals

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"sate/model"
)

const (
	islBandwidthMBps = 125.0
	sglBandwidthMBps = 25.0
)

// LoadDynamicTopologyFromFile loads a bidirectional contact schedule in seconds.
// A numNodes of zero includes node 0 and all satellite IDs through the largest ID.
func LoadDynamicTopologyFromFile(filePath string, numNodes int) ([]*model.SatelliteNode, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}
	var raw map[string][]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse contact schedule %q: %w", filePath, err)
	}
	if raw == nil {
		return nil, fmt.Errorf("contact schedule %q must be a JSON object", filePath)
	}

	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	links := make(map[[2]int][]model.TimeInterval)
	maxID := 0
	for _, key := range keys {
		srcText, dstText, _ := strings.Cut(key, "-")
		src, srcErr := strconv.Atoi(srcText)
		dst, dstErr := strconv.Atoi(dstText)
		if srcErr != nil || dstErr != nil || src < 0 || dst < 0 || src == dst || max(src, dst) == math.MaxInt {
			return nil, fmt.Errorf("invalid link %q: expected two distinct, nonnegative node IDs", key)
		}
		maxID = max(maxID, src, dst)
		if numNodes > 0 && maxID >= numNodes {
			return nil, fmt.Errorf("link %q exceeds the configured maximum node ID %d", key, numNodes-1)
		}
		pair := [2]int{min(src, dst), max(src, dst)}
		for index, encoded := range raw[key] {
			contact, err := decodeContact(encoded)
			if err != nil {
				return nil, fmt.Errorf("link %q contact %d: %w", key, index+1, err)
			}
			links[pair] = append(links[pair], contact)
		}
	}
	if numNodes == 0 {
		numNodes = maxID + 1
	}
	if numNodes < 2 {
		return nil, fmt.Errorf("contact schedule requires a ground station and at least one satellite")
	}

	nodes := make([]*model.SatelliteNode, numNodes)
	for id := range nodes {
		nodes[id] = model.NewSatelliteNode(id)
	}
	for pair, contacts := range links {
		src, dst := pair[0], pair[1]
		ordered, err := orderContacts(contacts)
		if err != nil {
			return nil, fmt.Errorf("link %d-%d: %w", src, dst, err)
		}
		bandwidth := islBandwidthMBps
		if src == 0 {
			bandwidth = sglBandwidthMBps
		}
		nodes[src].DynamicNeighbors[dst] = ordered
		nodes[dst].DynamicNeighbors[src] = ordered
		nodes[src].Bandwidths[dst] = bandwidth
		nodes[dst].Bandwidths[src] = bandwidth
	}
	return nodes, nil
}

func decodeContact(encoded json.RawMessage) (model.TimeInterval, error) {
	var contact model.TimeInterval
	if bytes.HasPrefix(encoded, []byte("[")) {
		var pair []*float64
		if err := json.Unmarshal(encoded, &pair); err != nil || len(pair) != 2 || pair[0] == nil || pair[1] == nil {
			return contact, fmt.Errorf("expected a contact array [start, end]")
		}
		contact.Start, contact.End = *pair[0], *pair[1]
	} else {
		var record struct {
			Start        *float64     `json:"start"`
			End          *float64     `json:"end"`
			RangeSamples [][]*float64 `json:"range_samples"`
		}
		decoder := json.NewDecoder(bytes.NewReader(encoded))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&record); err != nil {
			return contact, fmt.Errorf("parse contact: %w", err)
		}
		if record.Start == nil || record.End == nil {
			return contact, fmt.Errorf("contact requires numeric start and end times")
		}
		contact.Start, contact.End = *record.Start, *record.End
		for index, pair := range record.RangeSamples {
			if len(pair) != 2 || pair[0] == nil || pair[1] == nil || *pair[0] < 0 || *pair[1] < 0 {
				return contact, fmt.Errorf("range sample %d must be [time_s, distance_km] with nonnegative values", index+1)
			}
			if index > 0 && *pair[0] <= contact.RangeSamples[index-1].Time {
				return contact, fmt.Errorf("range sample times must be strictly increasing")
			}
			contact.RangeSamples = append(contact.RangeSamples, model.RangeSample{Time: *pair[0], DistanceKM: *pair[1]})
		}
	}
	if contact.Start < 0 || contact.Start >= contact.End {
		return contact, fmt.Errorf("contact times must satisfy 0 <= start < end")
	}
	return contact, nil
}

func orderContacts(contacts []model.TimeInterval) ([]model.TimeInterval, error) {
	sort.Slice(contacts, func(i, j int) bool {
		return contacts[i].Start < contacts[j].Start
	})
	ordered := contacts[:0]
	for _, contact := range contacts {
		if len(ordered) > 0 {
			previous := ordered[len(ordered)-1]
			if previous.Start == contact.Start && previous.End == contact.End && slices.Equal(previous.RangeSamples, contact.RangeSamples) {
				continue
			}
			if previous.End > contact.Start {
				return nil, fmt.Errorf("overlapping contact windows [%g, %g) and [%g, %g)", previous.Start, previous.End, contact.Start, contact.End)
			}
		}
		ordered = append(ordered, contact)
	}
	return ordered, nil
}
