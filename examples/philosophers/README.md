# Dining philosophers

Five philosophers sit around a table with one fork between each pair
of neighbors. Each needs both adjacent forks to eat. What can go wrong
if everyone follows the same rule?

Run the tests from the repository root.

```sh
go test -v ./examples/philosophers
```

The tests use two examples from section 4.5 of Allen B. Downey's
*The Little Book of Semaphores* (version 2.2.2). The flawed rules are
deliberate. Each test passes only if schedtest finds the expected
failure or the corrected rule survives the search.

## Deadlock stops everyone

In [TestDeadlock](forks_test.go), each fork is a Go mutex. Philosopher
0 takes fork 0, then tries to take fork 1. Philosopher 1 takes fork 1,
then tries to take fork 2, and so on around the table.

One failing schedule is `0,0,1,1,2,2,3,3,4,4`. Each philosopher takes
two steps, first starting and then picking up one fork. Now everyone
is waiting for a fork held by the next person.

```text
0 waits for 1 → 2 → 3 → 4 → 0
```

`TestDeadlock` calls `m.Explore` on a compiled machine to inspect the failure. It checks all
five entries in `Failure.WaitFor`, including the link from 4 back to 0.
The other two tests run the same meal with one rule changed.

- **Four seats.** A buffered channel admits four philosophers at a
  time. Even if each takes one fork, a fork remains free.
- **Reverse order.** Philosopher 0 reaches for fork 1 first. Now 0 and
  1 compete for the same first fork, so the circle cannot form.

These tests cover one meal per person. To see whether a philosopher
can wait forever while others keep eating, we need repeated meals.

## Starvation leaves one person waiting

[TestStarvation](starvation_test.go) models Tanenbaum's rule. A hungry
philosopher gets both forks together when neither neighbor is eating.
Finishing a meal gives both neighbors a chance to eat. A single mutex
protects those decisions, so the model treats each request or release
as one step.

The search checks two properties. Neighbors must never eat together,
and philosopher 0 must eventually eat. The first holds. The second
fails even with [weak fairness](../../docs/search.md#check-progress),
which requires every continuously runnable actor to get a turn.
Philosopher 0 has already asked for a meal and is blocked.

The replay test follows the pattern in section 4.5.6. Start with
requests in the order `2,4,0,1,3`. Then each person who finishes
immediately asks for another meal.

| Steps | Who finishes and asks again | Who is eating afterward | Who blocks 0 |
| --- | --- | --- | --- |
| Start | | 2 and 4 | 4 |
| `2,2` | 2 | 1 and 4 | 1 and 4 |
| `4,4` | 4 | 1 and 3 | 1 |
| `3,3` | 3 | 1 and 4 | 1 and 4 |
| `1,1` | 1 | 2 and 4 | 4 |

The table is back where it started. The same eight steps can repeat
forever. Everyone else finishes a meal each time around.
