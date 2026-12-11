# SATDISSEM

This repository contains the official implementation of our paper
**SATDISSEM: An Autonomous, State-Aware Large File Dissemination
Mechanism in Satellite Network**, accepted at IEEE INFOCOM 2027.

SATDISSEM simulates dissemination from a ground station to all satellites in a time-varying contact schedule. The simulator uses a virtual clock and reports completion time, opportunistic requests, truncation messages, and redundant data sent before cancellation.

Stable ISLs form the WASGs. Satellites exchange their own and merged WASG state over these links. A visiting satellite reports group-wide availability and demand to the ground station for seeding or patching. Stable links push missing chunks, while opportunistic links request chunks in order of scarcity among the receiver's active one-hop neighbors. Each direction can send independently and conflicting copies are truncated after the receiver sees a duplicate header.

## Run

With Go 1.24 or later, run the simulator with a contact schedule exported for your constellation.

```sh
go run . -topology intervals384.json -satellites 384 -chunks 500 -chunk-size-mb 10
```

Satellite IDs are consecutive, starting at 1, and ID 0 is the ground station. With `-satellites` omitted, the largest ID in the schedule determines the satellite count. Set it explicitly to include satellites absent from the contact data.

The default workload is 500 chunks of 10 MB (5 GB). For the 20 GB and 50 GB workloads, use `-chunks 2000` and `-chunks 5000`. The paper leaves the stable-link threshold and state exchange interval unspecified; the defaults here are 300 s and 1 s, configurable with `-stable-threshold` and `-state-interval`.

## Contact schedules

Each key identifies a bidirectional pair. Contacts use half-open intervals in seconds from the simulation start. Provide range samples for paper-style runs that model propagation from the distance between nodes.

```json
{
  "0-1": [
    {"start": 0, "end": 90, "range_samples": [[0, 2000], [45, 850], [90, 2100]]}
  ],
  "1-2": [[10, 600]],
  "2-3": []
}
```

Samples are `[time_s, distance_km]` in increasing time order. At any transfer time the simulator interpolates the distance, clamps outside the sampled interval to the nearest sample, and divides by the speed of light. Legacy `[start, end]` contacts and contacts without range samples use fixed propagation delays of 2 ms for ISLs and 10 ms for SGLs. Bandwidths are 1 Gbps for ISLs and 200 Mbps for SGLs.

The Walker/StarryNet schedules and distance traces for the paper experiments are external inputs. This repository runs SATDISSEM with a supplied schedule.

## Citation

If you find our work useful in your research, please consider citing:

```bibtex
@inproceedings{satdissem2027,
  title     = {SATDISSEM: An Autonomous, State-Aware Large File Dissemination Mechanism in Satellite Network},
  author    = {Author Names},
  booktitle = {IEEE INFOCOM},
  year      = {2027}
}
```
