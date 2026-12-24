# Plan for task 01: tests cover at least 90%

## Where it stood

82.9% of the statements without the simulated account. The largest gap was `cmd/cloudmon/main.go` with 23%: nothing tested the start, the commands or the end of the program from inside. After it came the paths for things that fail: details that can't be read, broken or unwritable files, Git errors.

## What counts

- All packages together, one number: the web tests rightly cover much of `internal/control`.
- Not `internal/oci/ocitest`. It is test code, and would only blur the number.
- No other exceptions.

## Steps

1. Test the program as it is used: set a password, serve, log in, end by SIGTERM. The region doesn't exist, so nothing reaches Oracle.
2. Test what goes wrong: a price must not look complete, an unwritten "Keep on" must not be promised, a broken file must stop the start.
3. `.github/coverage.sh` with the limit in one place. GitHub runs it with the race detector, in place of the plain tests, so the tests don't run twice.

## Left out on purpose

- Asking for the password at a terminal: it needs a pseudo-terminal, which the standard library doesn't offer.
- Errors that can't be caused without changing the code, such as a full disk between two writes.
