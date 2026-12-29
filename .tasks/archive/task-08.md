# Task 08: machines in the free tier

## Goal

A machine that Oracle gives for free doesn't use up the budget. The owner asked for it on 2026-12-29.

## Done when

- [x] `freeMachines` in the config names them. They and their boot disks cost nothing on the page, in the total, the budget and the limit per day.
- [x] What was counted for them before is taken back.
- [x] A machine whose size costs money is counted all the same, and the page says so.

## Result, 2026-12-29

- The rule needs both, the name and a size without a price, so that a wrong name can't hide costs.
- Taking a name out again counts its disk from then on, not for the time before.
- Oracle's limits of the free tier aren't checked: how many machines and how much disk space are free.
