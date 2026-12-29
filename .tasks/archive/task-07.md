# Task 07: count data drives and forgotten disks

## Goal

The costs include every disk of the account. Today only the boot disk of each machine counts, so the total is too low as soon as there is a data drive, and the budget (`budget.maxTotal`) says "finish" too late.

## Done when

- [x] Data drives (block volumes) are read, attached or not, and count by size and speed from the time they were made, also while their machine is off.
- [x] A boot disk that was kept when its machine was deleted counts too.
- [x] The page shows them with size, price per day and the machine they are attached to; one that is attached to nothing is marked, because it costs money for nothing.
- [x] They are in the total, the price per day and the budget.
- [x] When the list can't be read, the page says so and doesn't show a total that looks complete.
- [x] Tests with the simulated account, also for a drive that is made, moved and deleted between two looks.

## Notes

- Only reading. Making, attaching or deleting drives from the page isn't part of this.
- Oracle: `/volumes`, `/volumeAttachments`, `/bootVolumes`. See whether the policy of the monitor's own user already allows reading them; a wider one is the owner's decision.
- `internal/monitor`: `disks` and `Prices.hourly`; the prices per GB and speed are the same as for boot disks.

## Result, 2026-12-29

- `internal/monitor/drives.go` reads `/volumes`, `/bootVolumes` and `/volumeAttachments`, all of them or none. A boot disk is in its machine's costs as long as it has one, and in its own from the moment it is kept.
- The page has a list "Drives". The limit per day (`maxPerDay`) counts them too, which it didn't before, and a question about a kept disk says what it goes on costing.
- When the drives can't be read, the page says so, all sums are "at least", and nothing that costs more is started: the limit couldn't be checked. Stopping and deleting still work.
- A drive older than the monitor counts from the monitor's first look; its costs before belong into `usedBefore`.
- What nobody could see makes the sum "at least": a drive made and deleted between two looks, one that vanished from the list, a boot disk that was without its machine before the monitor saw it.
- Tried with the real account, only reading: the policy in the README allows it. Kept, moved and deleted drives were tried with the simulated account only.
