# Lock order

A bank moves money between accounts, and each account has its own lock.
An audit sums every balance under the bank's lock. Two directives in
[bank.go](bank.go) state the order the locks must be taken in.

```go
//schedtest:lockorder Bank.mu < Account.mu
//schedtest:lockorder Account.mu by id
```

Take the bank lock before any account lock. When locking two accounts,
take the lower ID first. `Open` requires increasing IDs so an audit can
lock accounts in creation order. `Transfer` rejects accounts from another
bank.

Run the tests from the repository root.

```sh
go test -v ./examples/lockorder
```

## The order holds

[TestBank](bank_test.go) runs two transfers in opposite directions next
to an audit. `Transfer` locks the lower ID first, and `Total` takes the
bank lock and then each account in ID order. Every schedule keeps the
order, and the audit always sees the full 200.

Why lock every account before reading any balance? Suppose the audit
reads account 1 and releases its lock. A transfer moves 20 from account
2 to account 1 before the audit reads account 2. The audit reports 180.
Holding the bank lock alone cannot prevent this because transfers move
money under the account locks.

## One actor exposes a lock order violation

[TestOneActorIsEnough](bank_test.go) needs only one actor. The first
out-of-order acquisition fails the test, even if nobody is waiting.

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
