package main

import (
	"flag"
	"fmt"
	"math"
	"os"

	"sate/algorithms"
	"sate/globals"
)

func main() {
	config := algorithms.DefaultConfig()
	topologyFile := flag.String("topology", "intervals384.json", "path to the contact schedule JSON")
	satelliteCount := flag.Int("satellites", 0, "number of satellites (0 infers the count from the largest node ID)")
	flag.IntVar(&config.ChunkCount, "chunks", config.ChunkCount, "number of file chunks")
	flag.Float64Var(&config.ChunkSizeMB, "chunk-size-mb", config.ChunkSizeMB, "size of one chunk in MB")
	flag.Float64Var(&config.StableThreshold, "stable-threshold", config.StableThreshold, "minimum stable ISL duration in seconds")
	flag.Float64Var(&config.StateInterval, "state-interval", config.StateInterval, "interval between neighbor state exchanges in seconds")
	flag.Parse()
	if flag.NArg() != 0 || *satelliteCount < 0 || *satelliteCount == math.MaxInt {
		flag.Usage()
		os.Exit(2)
	}

	numNodes := 0
	if *satelliteCount > 0 {
		numNodes = *satelliteCount + 1
	}
	nodes, err := globals.LoadDynamicTopologyFromFile(*topologyFile, numNodes)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	result, err := algorithms.Simulate(nodes, config)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	fmt.Printf("SATDISSEM: %d satellites, %d chunks × %g MB\n", len(nodes)-1, config.ChunkCount, config.ChunkSizeMB)
	fmt.Printf("Requests: %d, truncation messages: %d, wasted data: %.6f MB\n",
		result.Requests, result.TruncationMessages, result.WastedMB)
	if result.MissingChunks > 0 {
		fmt.Fprintf(os.Stderr, "Dissemination incomplete at %.6f s: %d missing chunk copies\n",
			result.CompletionTime, result.MissingChunks)
		os.Exit(1)
	}
	fmt.Printf("Dissemination completed in %.6f simulated seconds\n", result.CompletionTime)
}
