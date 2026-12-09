package algorithms_test

import (
	"math"
	"slices"
	"testing"

	"sate/algorithms"
	"sate/model"
)

func simulationNodes(count int) []*model.SatelliteNode {
	nodes := make([]*model.SatelliteNode, count)
	for id := range nodes {
		nodes[id] = model.NewSatelliteNode(id)
	}
	return nodes
}

func addContact(a, b *model.SatelliteNode, start, end, bandwidth float64) {
	contact := model.TimeInterval{Start: start, End: end}
	a.DynamicNeighbors[b.ID] = append(a.DynamicNeighbors[b.ID], contact)
	b.DynamicNeighbors[a.ID] = append(b.DynamicNeighbors[a.ID], contact)
	a.Bandwidths[b.ID] = bandwidth
	b.Bandwidths[a.ID] = bandwidth
}

func giveChunks(node *model.SatelliteNode, chunks ...int) {
	for _, chunk := range chunks {
		node.Fragments[chunk] = struct{}{}
	}
}

func simulate(t *testing.T, nodes []*model.SatelliteNode, chunkCount int, stableThreshold float64) algorithms.Result {
	t.Helper()
	config := algorithms.DefaultConfig()
	config.ChunkCount = chunkCount
	config.ChunkSizeMB = 1
	config.StableThreshold = stableThreshold
	config.StateInterval = 0.02
	result, err := algorithms.Simulate(nodes, config)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func checkChunks(t *testing.T, node *model.SatelliteNode, want ...int) {
	t.Helper()
	got := model.FragmentList(node.Fragments)
	if !slices.Equal(got, want) {
		t.Errorf("node %d holds %v, want %v", node.ID, got, want)
	}
}

func TestSimulateWaitsForReceptionBeforeForwarding(t *testing.T) {
	t.Run("ground source", func(t *testing.T) {
		nodes := simulationNodes(3)
		addContact(nodes[0], nodes[1], 0, 2, 1)
		addContact(nodes[1], nodes[2], 0, 0.5, 10)

		result := simulate(t, nodes, 1, 3)

		checkChunks(t, nodes[1], 0)
		checkChunks(t, nodes[2])
		if result.MissingChunks != 1 {
			t.Errorf("missing chunks = %d, want 1", result.MissingChunks)
		}
	})

	t.Run("satellite source", func(t *testing.T) {
		nodes := simulationNodes(4)
		giveChunks(nodes[1], 0)
		addContact(nodes[1], nodes[2], 0, 4, 1)
		addContact(nodes[2], nodes[3], 0, 0.5, 10)

		result := simulate(t, nodes, 1, 3)

		checkChunks(t, nodes[2], 0)
		checkChunks(t, nodes[3])
		if result.MissingChunks != 1 {
			t.Errorf("missing chunks = %d, want 1", result.MissingChunks)
		}
	})
}

func TestSimulateRejectsChunkThatCannotFitContact(t *testing.T) {
	nodes := simulationNodes(2)
	addContact(nodes[0], nodes[1], 0, 0.5, 1)

	result := simulate(t, nodes, 1, 3)

	checkChunks(t, nodes[1])
	if result.MissingChunks != 1 {
		t.Errorf("missing chunks = %d, want 1", result.MissingChunks)
	}
}

func TestSimulateUsesContactScheduleTime(t *testing.T) {
	nodes := simulationNodes(2)
	addContact(nodes[0], nodes[1], 50_000, 50_001, 10)

	result := simulate(t, nodes, 1, 3)

	checkChunks(t, nodes[1], 0)
	if result.MissingChunks != 0 || result.CompletionTime < 50_000.1 || result.CompletionTime > 50_001 {
		t.Errorf("completed at %.6f s with %d missing chunks, want completion in [50000.1,50001]", result.CompletionTime, result.MissingChunks)
	}
}

func TestSimulateStableLinkPushesWithoutRequests(t *testing.T) {
	nodes := simulationNodes(3)
	giveChunks(nodes[1], 0, 1)
	addContact(nodes[1], nodes[2], 0, 4, 10)

	result := simulate(t, nodes, 2, 3)

	checkChunks(t, nodes[2], 0, 1)
	if result.MissingChunks != 0 || result.Requests != 0 {
		t.Errorf("stable push produced %d missing chunks and %d requests, want neither", result.MissingChunks, result.Requests)
	}
	if result.CompletionTime < 0.2 || result.CompletionTime > 0.5 {
		t.Errorf("completion time = %.6f s, want two transmissions of about 0.1 s", result.CompletionTime)
	}
}

func TestSimulateOpportunisticLinkUsesLocalScarcity(t *testing.T) {
	nodes := simulationNodes(9)
	receiver := nodes[1]
	for _, neighbor := range nodes[2:4] {
		giveChunks(neighbor, 0)
		// These neighbors can share metadata, but their rates do not allow a payload.
		addContact(receiver, neighbor, 0, 0.2, 1)
	}
	source := nodes[4]
	giveChunks(source, 0, 1)
	addContact(receiver, source, 0.05, 0.2, 10)
	for _, distant := range nodes[5:] {
		giveChunks(distant, 1)
	}

	result := simulate(t, nodes, 2, 3)

	// Chunk 0 is rarer globally. Only chunk 1 is missing from the receiver's neighbors.
	checkChunks(t, receiver, 1)
	if result.Requests == 0 {
		t.Error("opportunistic transfer did not issue a request")
	}
}

func TestSimulateParallelReceivesAreTrackedPerChunk(t *testing.T) {
	t.Run("distinct chunks can arrive together", func(t *testing.T) {
		nodes := simulationNodes(4)
		giveChunks(nodes[1], 0)
		giveChunks(nodes[2], 1)
		addContact(nodes[1], nodes[3], 0, 1.75, 1)
		addContact(nodes[2], nodes[3], 0, 1.75, 1)

		result := simulate(t, nodes, 2, 1)

		checkChunks(t, nodes[3], 0, 1)
		if result.TruncationMessages != 0 || result.WastedMB != 0 {
			t.Errorf("distinct chunks caused %d truncations and %.6f MB waste", result.TruncationMessages, result.WastedMB)
		}
	})

	t.Run("duplicate is truncated after propagation", func(t *testing.T) {
		nodes := simulationNodes(4)
		giveChunks(nodes[1], 0)
		giveChunks(nodes[2], 0)
		addContact(nodes[1], nodes[3], 0, 2, 1)
		addContact(nodes[2], nodes[3], 0, 2, 1)

		result := simulate(t, nodes, 1, 1)

		checkChunks(t, nodes[3], 0)
		if result.TruncationMessages != 1 {
			t.Errorf("truncation messages = %d, want 1", result.TruncationMessages)
		}
		// The default ISL propagation time is 2 ms, at 1 MB/s.
		if math.Abs(result.WastedMB-0.004) > 1e-6 {
			t.Errorf("wasted data = %.6f MB, want 0.004 MB", result.WastedMB)
		}
		if result.CompletionTime < 1 || result.CompletionTime > 1.1 {
			t.Errorf("completion time = %.6f s, want about one full transfer", result.CompletionTime)
		}
	})

	t.Run("losing sender retries while winner is still transmitting", func(t *testing.T) {
		nodes := simulationNodes(4)
		giveChunks(nodes[1], 0)
		giveChunks(nodes[2], 0, 1)
		addContact(nodes[1], nodes[3], 0, 1.25, 1)
		addContact(nodes[2], nodes[3], 0.03, 1.25, 1)

		result := simulate(t, nodes, 2, 1)

		// The second chunk cannot fit if its sender waits for the first one to finish.
		checkChunks(t, nodes[3], 0, 1)
		if result.TruncationMessages != 1 {
			t.Errorf("truncation messages = %d, want 1", result.TruncationMessages)
		}
	})
}

func TestSimulateGroundInjectionUsesStableGroupState(t *testing.T) {
	t.Run("phase one seeds chunk absent from the group", func(t *testing.T) {
		nodes := simulationNodes(4)
		giveChunks(nodes[2], 1)
		giveChunks(nodes[3], 0)
		addContact(nodes[1], nodes[3], 0, 4, 0.1)
		addContact(nodes[0], nodes[1], 0.1, 0.25, 10)

		simulate(t, nodes, 2, 3)

		checkChunks(t, nodes[1], 1)
	})

	t.Run("phase one prefers chunk with less ground send history", func(t *testing.T) {
		nodes := simulationNodes(3)
		addContact(nodes[0], nodes[1], 0, 0.15, 10)
		addContact(nodes[0], nodes[2], 0.2, 0.35, 10)

		simulate(t, nodes, 2, 3)

		first, second := model.FragmentList(nodes[1].Fragments), model.FragmentList(nodes[2].Fragments)
		if len(first) != 1 || len(second) != 1 || first[0] == second[0] {
			t.Errorf("separate groups received %v and %v, want one different chunk each", first, second)
		}
	})

	t.Run("phase one collects a multihop group report", func(t *testing.T) {
		nodes := simulationNodes(5)
		giveChunks(nodes[2], 0)
		giveChunks(nodes[4], 0)
		addContact(nodes[1], nodes[3], 0, 4, 0.1)
		addContact(nodes[3], nodes[4], 0, 4, 0.1)
		addContact(nodes[0], nodes[2], 0, 0.15, 10)
		addContact(nodes[0], nodes[1], 0.2, 0.35, 10)

		simulate(t, nodes, 2, 3)

		checkChunks(t, nodes[2], 0, 1)
		// Without node 4's report, the station would favor chunk 0 by its send history.
		checkChunks(t, nodes[1], 1)
	})

	t.Run("phase two chooses the higher group demand", func(t *testing.T) {
		nodes := simulationNodes(4)
		giveChunks(nodes[2], 0)
		giveChunks(nodes[3], 0, 1)
		addContact(nodes[1], nodes[2], 0, 4, 0.1)
		addContact(nodes[1], nodes[3], 0, 4, 0.1)
		addContact(nodes[0], nodes[1], 0.1, 0.25, 10)

		simulate(t, nodes, 2, 3)

		checkChunks(t, nodes[1], 1)
	})
}

func TestSimulateRefreshesWASGReportsAfterReconnection(t *testing.T) {
	nodes := simulationNodes(4)
	addContact(nodes[1], nodes[2], 0, 1, 1)
	addContact(nodes[1], nodes[2], 4, 30, 1)
	addContact(nodes[2], nodes[3], 2, 30, 1)
	addContact(nodes[0], nodes[3], 4, 20, 1)

	result := simulate(t, nodes, 1, 0.5)

	if result.MissingChunks != 0 || result.CompletionTime >= 20 {
		t.Fatalf("reconnected WASG did not receive the injection: %+v", result)
	}
}

func TestSimulateRequestsOnlyCandidateWhileOtherStateIsInFlight(t *testing.T) {
	nodes := simulationNodes(4)
	giveChunks(nodes[1], 0)
	addContact(nodes[1], nodes[2], 0, 0.112, 10)
	addContact(nodes[2], nodes[3], 0, 2, 10)
	for _, endpoints := range [][2]int{{2, 3}, {3, 2}} {
		nodes[endpoints[0]].DynamicNeighbors[endpoints[1]][0].RangeSamples = []model.RangeSample{
			{Time: 0, DistanceKM: 6000},
		}
	}

	result := simulate(t, nodes, 1, 1)

	if result.Requests != 1 || result.MissingChunks != 0 {
		t.Fatalf("an unrelated neighbor's state blocked the only candidate: %+v", result)
	}
}
