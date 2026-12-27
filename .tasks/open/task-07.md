# Task 07: count data drives and forgotten disks

## Goal

The costs include every disk of the account. Today only the boot disk of each machine counts, so the total is too low as soon as there is a data drive, and the budget (`budget.maxTotal`) says "finish" too late.

## Done when

- [ ] Data drives (block volumes) are read, attached or not, and count by size and speed from the time they were made, also while their machine is off.
- [ ] A boot disk that was kept when its machine was deleted counts too.
- [ ] The page shows them with size, price per day and the machine they are attached to; one that is attached to nothing is marked, because it costs money for nothing.
- [ ] They are in the total, the price per day and the budget.
- [ ] When the list can't be read, the page says so and doesn't show a total that looks complete.
- [ ] Tests with the simulated account, also for a drive that is made, moved and deleted between two looks.

## Notes

- Only reading. Making, attaching or deleting drives from the page isn't part of this.
- Oracle: `/volumes`, `/volumeAttachments`, `/bootVolumes`. See whether the policy of the monitor's own user already allows reading them; a wider one is the owner's decision.
- `internal/monitor`: `disks` and `Prices.hourly`; the prices per GB and speed are the same as for boot disks.
