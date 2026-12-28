<!-- SPDX-FileCopyrightText: Benjamín Peker and Aztarn contributors -->
<!-- SPDX-License-Identifier: AGPL-3.0-or-later -->

# The agent before and after 007

Spec 007 FR-029. The benchmark `agent` with the rates of the profile `reference` (100 simultaneous calls, 10,000 RTP packets per second), here with 5 new calls every second and media that goes on from one leg to the other, and a window of 60 seconds. `before` is commit `84a17f1`, and `after` has the streams in progress and the shorter fingerprints. The runs alternate, so that what the host does at the same time counts for both. The host is a virtual machine of 8 cores, not the reference hardware, so the values are to be compared with each other and not with the budgets.

| Run | Processor before | Processor after | Memory before | Memory after | Network before, by call | Network after |
|---|---|---|---|---|---|---|
| 1 | 4.98 % of one core | 5.17 % | 36.1 MiB | 32.6 MiB | 173.0 bytes/s | 173.6 bytes/s |
| 2 | 4.70 % | 5.42 % | 36.2 MiB | 31.8 MiB | 172.8 bytes/s | 173.7 bytes/s |
| 3 | 4.53 % | 5.17 % | 36.1 MiB | 36.6 MiB | 173.3 bytes/s | 173.4 bytes/s |
| Mean | 4.74 % | 5.25 % | 36.1 MiB | 33.7 MiB | 173.0 bytes/s | 173.6 bytes/s |

Disk writes were 0 in every run. Three earlier runs of `before` alone gave 4.65, 5.22 and 4.67 % and 32.1, 36.0 and 32.2 MiB, so the memory of both is the same within what one run differs from another.

## What it says

- **Processor**: 0.5 points of a core more, a tenth of what the agent used, with 5 new calls every second and up to 64 streams in progress looked at for each one.
- **Memory**: no increase that can be measured.
- **Network**: 0.6 bytes per second and call more, of the 4,096 of the budget.

## Budgets and decision D22

On this virtual machine the agent was over the budgets of processor (1 % of a core) and memory (30 MiB) before the change as well, so these runs cannot tell whether they are met on the reference hardware. The change is not what exceeds them, and decision D22 is not applied. The measurement on the reference hardware is still to be done, as for the features before this one; `rtp.in_progress.enabled: false` returns the agent to the first packets of each stream if it were needed there.
