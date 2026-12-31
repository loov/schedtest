# Agent notes

## Commit messages

Follow the Go project style.

```
report: show the cause from the shorter schedule

Minimization can change the state that triggers a violation. Show
the cause from the same replay as the steps so the values agree.

Fixes #12
```

- First line is `area: what changed`. The area is the file or part of the
  project the change touches (`model`, `compiler`, `report`, `search`).
  Use `all:` for repo-wide changes.
- The summary after the colon is lowercase and has no trailing period. It
  completes the sentence "This change modifies schedtest to ...". Keep
  the whole line under about 70 characters.
- Leave a blank line, then the body. Wrap it at 72 columns.
- The body explains why: what was wrong, what the change does about it,
  anything a reviewer would otherwise have to dig for. The diff already
  shows how.
- Use full sentences. Plain text, no markdown headings, no bullet soup.
- Skip the body only when the summary says everything.
- Put references like `Fixes #12` or `Updates #12` at the end.
- No `Co-Authored-By` or other attribution trailers.

## Unslop commit messages

Before committing, reread the message and fix these:

- Puffery and AI words. "enhance", "robust", "seamless", "leverage",
  "crucial", "comprehensive", "streamline", "ensure", "delve". Say what
  happened: "add", "fix", "remove", "use".
- Selling the change. "greatly improves", "significantly faster". Give the
  number or drop the adverb.
- Restating the diff. "Update report.go and artifacts.go" or a list of every
  touched function. Say why instead.
- Filler. "This commit", "In order to", "It is worth noting that". Start
  with the point.
- Padding the list. Don't force three bullets when there is one reason.
  Don't add "Also improved readability" for changes nobody asked about.
- Punctuation tells. No em dashes, no bold, no emoji, straight quotes only.
  Avoid colons mid-sentence, the one after the area prefix is the exception.
- Passive voice. "the cache is invalidated" becomes "reload clears the
  cache".
- Hedging. "should probably help with" becomes what it does, or say plainly
  that it is untested.

Last check: if the sentence would fit unchanged in another project's log,
it says nothing about this one. Rewrite or cut it.

## Workflow

Commit each change as soon as it is implemented and builds, one commit
per logical change.

Run `go test -timeout 1h ./...` for the full suite. After touching shared
state, also run `CGO_ENABLED=1 go test -race -timeout 2h . ./internal/modeltest`.
Some regressions show up only under the race detector.

When fixing a bug, look for the same operation in the native runner,
typed snapshots, managed frames and the value search. Check paired paths
such as exploration and verification, or `errors.Is` and `errors.Unwrap`.
Cover each affected path before committing.

A check that decides whether something is safe lists the shapes it knows
are safe and refuses every other one with an error that names the line.
A list of unsafe shapes lets the next new shape through.

Before fixing a bug, list other ways to trigger it through helpers,
closures, pointers, aliases, loops and generic types. Test each one
and include correct programs that the fix must still accept.

Do not compare printed expressions, names or messages to decide whether two
things are the same. Compare the types.Object or the position, or keep a
flag.

After changes to locks, waits, timers or shared memory, run the
[cross-checks](docs/architecture.md#cross-check-the-search-modes)
before handing back the change. They exercise `SharedMemory` and each
applicable reduction, using `Verify` on small searches.

`go test -tags crosscheck -timeout 1h . ./internal/modeltest ./examples/...`

If you write a random test to check a fix, commit it with the fix.
