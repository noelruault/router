# The queue in queue.txt stops accepting work

## What happens

After the first error, `Submit` blocks forever.

## Established

- The workers have returned by then (seen in a goroutine dump).

## Ruled out

- A larger buffer: it only blocks later.

## Questions

1. What still holds the channel open once the workers are gone?
2. Which side should close it?
