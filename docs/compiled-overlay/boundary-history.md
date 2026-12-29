# Test binary measurements during migration

These results describe earlier revisions. A guarded build trapped
dispatch to the interpreter and generated plans while both were
still available. Current builds use [compiled scenarios](boundary.md).
See the [retirement measurements](retirement.md) for the final comparison.

## Package coverage

The [package study](../../compiled_package_test.go) builds the
internal/modeltest sites together, including diagnostics for rejected
setups. With Go 1.27.5 on linux/amd64, the binary containing 1,315
registrations at `79ab400d` took 139,668,974 bytes. Thirteen tests passed
with both interpreter entry points and plan lookup trapped. These
exercise channels, progress, scripts, failure reports and deliberate
rejections. The [inventory](../../compiled_inventory_test.go) requires
a successful test event for each selection. Missing tests, skips and
failures have separate outcomes. The binary size includes test code,
diagnostics and the traps. It illustrates the
cost of linking every supported setup for a package even if only one
test runs.

At `25b91a71`, the binary with 1,315 registrations took 142,212,351
bytes. The expanded selection runs 43 invocations including individual
mutation and dependency subtests, concurrent searches, case inputs
and [channel wait histories](channels.md#causes-and-waits). Of these,
25 check ordinary success, 16 check a violation and two check
rejection. All must pass their original assertions. A parent test
that ran without the requested subtest cannot satisfy the inventory.

At `0b8015fa`, the same 1,315 registrations took 142,325,620 bytes.
All 79 selected invocations passed with both earlier runners disabled.
Of these, 44 check ordinary success, 27 check a violation and eight
check rejection. The [seeded searches](../../internal/modeltest/seeded_test.go)
use three seeds with and without coverage. They serialize and restore
the checkpoint after each successful path, compare the whole search
order with an uninterrupted search and replay the failing schedule
in native Go. These options change the search within one binary.
The model configuration still uses its default values.

At `2690aa32`, the binary with 1,315 registrations took 142,737,976
bytes. All 84 guarded invocations passed. Of these, 44 check ordinary
success, 31 check violations and nine check rejection. The five new
invocations cover replay of an invariant, a script, an implicit case
invariant, an actor assertion with a copied input and refusal to
project a stuttering path.

At `3a745000`, the same 1,315 registrations took 142,754,573 bytes.
All 86 selected invocations passed with both earlier runners disabled.
There were 44 ordinary successes, 33 expected violations and nine
expected rejections. [TestNativeAliasPanic](../../internal/modeltest/native_shadow_test.go)
and [TestReplayNativePanicText](../../internal/modeltest/progress_test.go)
exercise the new panic comparison.

At `86bf35ee`, the guarded package passed 88 invocations. The two
new selections run the default rows of [TestScriptEntryLabel](../../internal/modeltest/script_test.go)
and [TestSharedMemory](../../internal/modeltest/memory_test.go). The
first resolves a named choice when the actor and both pauses share
a label. The second completes both increments.

The separate `configurations.json` inventory runs seven selections
in a reference binary. The same script resolves to `0,0,0.1` under
the default, reference and comparison modes. Scheduling individual
memory accesses exposes a lost increment in both optimized and
reference modes. Protecting the increments with a mutex passes in
comparison mode.

At `dc3d6adf` the guarded binary passed 89 invocations, including
the reference row of TestScriptEntryLabel. The two rows of that
test use one registration. At `4f22db10` the comparison row brought the
total to 90. At `d5020848` the total reached 93. The [three recovery
tests](../../internal/modeltest/recover_test.go) cover a callback
that panics while holding a lock, a deferred acquisition that can
park before recovery, and a bounds error that escapes after the
recovering helper has returned. All three use the original tests
with both old runners disabled.

At `62e0adbe` all 106 guarded invocations passed, including 55
successes, 39 expected violations and 12 expected rejections. All
seven reference selections kept their original results. The binary
took 167,651,355 bytes with 1,335 registrations, including 20 shared
memory variants. Each [registration file](../../boundary_build.go)
uses a name like `zz_schedtest_machine386_test.go`. Go would treat
a bare `_386` suffix as an architecture constraint and silently omit
that setup on amd64. The [selection test](../../boundary_build_test.go)
checks the filenames on amd64 and 386.

With the compiler at `98da3338` and selections at `de8be9cf`, the
guarded run passed 113 invocations. There were 60 successes, 39
expected violations, 13 expected rejections and one instruction
limit. The seven reference selections retained their results.
The binary took 173,778,615 bytes for 1,335 registrations. The new
checks cover paired worker writes, a mutex loop, the fast loop limit,
Once dependencies and zero or in-use synchronization fields.

At `7426c186` the run passed 118 invocations. It recorded 65 successes,
39 expected violations, 13 expected rejections and one instruction
limit. All seven reference selections retained their results. The
binary took 178,188,441 bytes for 1,337 registrations. The five added
checks cover generic case binding, synchronization and three map
iteration tests.

The [word operation tests](../../internal/ssac/testdata/variants/bits_test.go)
add a platform integer check and TestYield to both runs. TestYield
checks four steps by default and three with the retry helper replaced
by one yield. The guarded binary passed 120 selections, including
67 successes, 39 expected violations, 13 expected rejections and one
instruction limit. All nine reference selections passed.

Adding TestFSSentinelAliases brought the totals to 121 guarded
selections and ten reference checks. Its configuration names both
exports of each filesystem error. The test checks five pairs of
aliases and distinguishes a missing file from an existing file.
Emitting another copy of each unaffected machine increased the test
binary to 308,458,354 bytes. Reusing the ordinary registrations
reduced it to 183,375,272 bytes with the same selections and results.

TestImportedSentinel appends declarations to the source file that
contains its four anonymous setups. Registering those setups under
the test’s own edit brought the totals to 122 guarded selections and
eleven reference checks. The host test still reads the original file.

The [logical clock](../../compiled_clock_test.go) added nine original
selections. TestEntryClock finds the expected violation when the
reader starts late. Four TestGoBehavior cases check arithmetic
around the zero time, the current time and a model limit. A fifth
stops a timer and a ticker with the longest duration. TestTimeArithmetic
and TestLastClock check duration units and differences at the end of
the clock. TestModeledConversion accepts a time alias and rejects two
conversions that would expose the underlying representation.

The [parked reader](../../internal/modeltest/sync_test.go) uses the case
input as an actor name. Its four operations run with three verified
reductions. The two [load-then-close tests](../../internal/modeltest/litmus_test.go)
find the expected late start. All 134 guarded selections matched at
`2db38bae`, including 42 violations, 13 rejections and two model limits.
The binary had 1,383 registrations and occupied 236,813,448 bytes.
The reference run checked 13 selections.

At `2c5ea87f` the [package study](../../compiled_package_test.go)
passed **146 guarded selections**. The total includes 79 passes,
52 expected violations, 13 expected rejections and two model limits.
All 25 selections repeated in the reference package agreed. The
ordinary overlay used 1,414 registration files before adding source
variants. The final test binary occupied 262,443,011 bytes.

Those fixed-layout comparisons include 14 of the 46 setups in
[`TestLitmus`](../../internal/modeltest/litmus_test.go). Two test
waiting readers and writers. The other twelve require a specific
failure, including lost notifications and operations before a channel
close. Each test selects its memory settings and exercises the
default search, partial order, dynamic order, DPOR and automatic
selection. The [managed frame survey](results.md#managed-frame-coverage) now runs
all 46 setups in one guarded test.

## Whole command timing

Use the revisions named below for these commands. The old
`TestModel` depended on direct execution in the parent and now
reports a missing compilation boundary.

The [PageHits fixture](../../internal/ssac/testdata/boundary/batch/batch_test.go)
uses the same Compile and Explore calls under both tests. TestBoundary
puts the search inside Run. Each invocation compiles one machine
and searches it the requested number of times. Every search must
visit 1,120 states and execute 2,804 steps in 1,688 paths.

Median wall time includes the outer go command, test startup, source
analysis, child build and execution where applicable. These are warm
build cache measurements with test-result caching disabled.

### Reusing the test binary

On this fixture, the first cache hit saves more time than the miss
costs. For one search, checking and storing the build adds 64.9 ms
to the first invocation. Reuse saves 241.5 ms on the next one.
The entry takes 21.5 MiB on disk.

| Searches per command | TestModel | Run off | Run miss | Run hit |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 181.2 ms | 415.0 ms | 479.9 ms | 173.5 ms |
| 256 | 576.1 ms | 464.1 ms | 530.3 ms | 222.8 ms |

Compared with disabling the binary cache, a hit reduces command time
by 58.19% for one search and 51.98% for 256. A miss adds 15.64% and
14.27% respectively. Compared with TestModel, hits save 4.23% and
61.32%. All six comparisons have p < 0.001 in benchstat with 20
samples per case. These times include the cost of checking both build
graphs on a hit. They do not measure a cold Go build cache.
The [row-buffer study](results.md#building-the-row-buffer-tests)
also measures empty Go caches, repeated tests, a full package and
the cost of loading dependencies that have no usable setups.

The [160 samples](cache-samples.csv) use 33314c16 on linux/amd64,
Go 1.27.5, AMD Ryzen 9 9950X3D2, GOMAXPROCS=8 and GOMEMLIMIT=4GiB.
From the batch fixture directory, pin the commands to CPUs 0–7 and
16–23. Prime one absolute cache directory with TestBoundary. Warm
each case once, then time the commands below with a monotonic clock.
Set `SCHEDTEST_STUDY_BATCH` to 1 and then 256. Reverse the order of
all eight commands on even rounds. Prepare a new empty directory
for each miss before starting the clock. Check the verbose output for
`building compiled tests` or `reusing compiled tests` as appropriate.

```sh
SCHEDTEST_SSA_CACHE="$primed" go test -count=1 -v -run '^TestModel$' .
SCHEDTEST_SSA_CACHE=off go test -count=1 -v -run '^TestBoundary$' .
SCHEDTEST_SSA_CACHE="$empty" go test -count=1 -v -run '^TestBoundary$' .
SCHEDTEST_SSA_CACHE="$primed" go test -count=1 -v -run '^TestBoundary$' .
```

### Before binary reuse

| Searches per command | TestModel | TestBoundary | Difference |
| ---: | ---: | ---: | ---: |
| 1 | 181.3 ms | 413.9 ms | +128.25% |
| 173 | 448.3 ms | 447.4 ms | Inconclusive |
| 256 | 577.0 ms | 464.3 ms | −19.52% |

One search costs an extra 232.6 ms with the boundary. The gap
changes by 345.2 ms across the next 255 searches, about 1.35 ms
saved per additional search. Linear interpolation predicts a crossover
at 173 searches. In a separate run there, benchstat found no significant
difference (p = 0.265). Both endpoint differences have p < 0.001.
These figures describe the original boundary, which requested a
build on every invocation.

The [120 samples](boundary-samples.csv) use the code at dd5ab7fc
on linux/amd64, Go 1.27.5, AMD Ryzen 9 9950X3D2, GOMAXPROCS=8
and GOMEMLIMIT=4GiB. Run from the batch fixture directory with
affinity to CPUs 0–7 and 16–23. Warm both tests once. For 20 rounds
time each of the following commands separately with a monotonic clock.
Reverse the order on even rounds.

```sh
export SCHEDTEST_SSA_CACHE=off
SCHEDTEST_STUDY_BATCH=1 go test -count=1 -run '^TestModel$' .
SCHEDTEST_STUDY_BATCH=1 go test -count=1 -run '^TestBoundary$' .
SCHEDTEST_STUDY_BATCH=256 go test -count=1 -run '^TestModel$' .
SCHEDTEST_STUDY_BATCH=256 go test -count=1 -run '^TestBoundary$' .
```

Repeat the paired comparison separately with 173 searches per command.
