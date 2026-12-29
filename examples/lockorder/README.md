# Lock order

A bank moves money between accounts, and each account has its own lock.
An audit sums every balance under the bank's lock. Two directives in
[bank.go](bank.go) state the order the locks must be taken in.

```go
//schedtest:lockorder Bank.mu < Account.mu
//schedtest:lockorder Account.mu by id
```

The first says the bank lock comes before any account lock. The second
says two account locks are taken by increasing `id`. `Open` enforces this
order under the bank lock, and
`Transfer` rejects accounts from another bank. The directives are
comments, so the package builds and runs without schedtest.

Run the tests from the repository root.

```sh
go test -v ./examples/lockorder
```

## The order holds

[TestBank](bank_test.go) runs two transfers in opposite directions next
to an audit. `Transfer` locks the lower ID first, and `Total` takes the
bank lock and then each account in ID order. Every schedule keeps the
order, and the audit always sees the full 200.

The first version of `Total` in this example locked one account at a
time. The search found an audit that read 180: it read account 1, a
transfer moved 20 from account 2 to account 1, and then it read
account 2. The bank lock did not stop transfers, so the audit now
locks every account before reading the first balance. The balances
form a snapshot when it acquires the last lock. The audit then releases
each account lock as soon as it has read that balance.

## One actor exposes a lock order violation

A deadlock between two locks needs two actors that each hold one lock
and wait for the other, at just the wrong moment. A search finds it
only if it reaches that schedule.

With a declared order, schedtest fails the first time any actor takes a
lock against it. [TestOneActorIsEnough](bank_test.go) runs each mistake
with a single actor. Neither transfer needs a competing actor to expose the bug.

- `transferInArgumentOrder` locks the source account first. Moving
  money from account 2 to account 1 breaks the order by `id`.
- `transferAndRecord` counts the transfer in the bank while it still
  holds both accounts. That breaks `Bank.mu < Account.mu`, and next to
  an audit it could wait forever.

```text
took lockorder.Account.mu with id 1 while holding one with id 2, but the lock order at bank.go:13 takes them by increasing id
took lockorder.Bank.mu while holding lockorder.Account.mu, but the lock order at bank.go:12 takes lockorder.Bank.mu first
```

The [contracts guide](../../docs/contracts.md#lock-order) describes the
directive.
