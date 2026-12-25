# Task 05: a page for the news, with its history

## Goal

The owner can read back what happened, on a page of its own: news no longer pushes the machines down.

## Done when

- [x] `/news` shows every message, the newest first, 50 a page.
- [x] Replaced and ended messages stay in the history, marked, and are no longer to be done.
- [x] The machine list only links there, with the number of things to do.
- [x] A long file needs little memory; a broken or strange one doesn't break a page.
- [x] README and tests.

## Result

2026-12-25: as above. One line at a time is read, of the last 8 MB of the file; if it is longer, the page says so. Nothing deletes old messages.
