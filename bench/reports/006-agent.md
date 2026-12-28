<!-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# The agent before and after 006

Spec 006 FR-039 and SC-011. The benchmark `agent` with the rates of the profile `reference` (100 simultaneous calls, 10,000 RTP packets per second) and a window of 60 seconds, 2026-12-27. The two programs took turns, with the same benchmark program: `before` is commit `0037b2f`, and `after` the end of 006. The host is a virtual machine of 8 cores, not the reference hardware, so the values are to be compared with each other and not with the budgets.

| Run | Processor before | after | Memory before | after |
|---|---|---|---|---|
| 1 | 4.93 % of one core | 5.05 % | 31.4 MiB | 31.9 MiB |
| 2 | 4.75 % | 5.30 % | 31.5 MiB | 32.1 MiB |
| 3 | 4.63 % | 4.72 % | 31.2 MiB | 31.9 MiB |
| Mean | 4.77 % | 5.02 % | 31.4 MiB | 32.0 MiB |

Disk writes were 0 and the network 137 bytes per second and call, in every run.

- **Processor**: the runs overlap (4.63 to 4.93, and 4.72 to 5.30), so three of each show no difference beyond the variation between runs.
- **Memory**: 0.6 MiB more, in the three pairs and above the variation between runs (0.2 MiB). The code that the agent runs did not change. The agent and the collector are the same program, which grew from 46.1 to 49.8 MB, and more pages of its file are in memory: 22.7 MiB instead of 22.0. The kernel can take those pages back. What the packages allocate at the start grew by 32 KiB.
