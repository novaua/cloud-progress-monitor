# Task 09: a page for the runs

## Goal

The owner asked for it on 2026-12-29: see on the page how a run (a sprint of the agents, with an agreed length) goes, and how the earlier ones went.

## Done when

- [x] While a run goes on, the main page says how much time is left, and whether work goes on or waits, and for what.
- [x] A page lists the runs, the newest first: planned and real begin and end; time worked; time waited, by reason (the agents' limit, an answer of the owner, nothing to do); why it ended.
- [x] For each: merged pull requests, bugs found and fixed, questions asked and still open, what the machines cost.
- [x] A run without numbers for something says so; nothing is guessed.
- [x] The page works without JavaScript and at phone width.

## Notes

- Like the news: another program writes a file, the page only reads it. So no token for GitHub in the service, and no names of machines or projects in this repository.
- The costs come from the file too: the service counts a machine's hours since it first saw it, not for a stretch of time, and doesn't hear when another program starts a machine.
- The usage of the agents' accounts isn't shown: the owner has it elsewhere.

## Result

`runsFile` in the config names a JSON file; `internal/runs` reads and checks it, `/runs` shows the table, and the main page has the current run with the time left or what it waits for. A run whose times can't be is left out and counted. The program that writes the file isn't part of this repository. The page was tested as HTML, not looked at in a browser.
