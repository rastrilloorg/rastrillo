# 🤖 The outbox

Some work must be saved with a change so it can be delivered later, even
if the app restarts: a receipt email, a webhook or a message scheduled
for tomorrow. The outbox stores that work in your database, in the same
transaction as the change that caused it. Either the order and its email
task are both saved, or neither is. A drain delivers the task and
follows the kind's retry policy when a send fails or is interrupted.

## Outbox, jobs or background

Ask what happens if the app restarts in the middle.

- Losing it is fine, or someone can start it again: use
  [`background`](/docs/reference/background) or
  [`jobs`](/docs/jobs). They live in memory and a restart ends them.
- Losing it is a bug, because someone was promised it: use the outbox.

The outbox is for sending something out of the app. Keep a long
computation in `jobs`, where a person can watch its progress.

## Wiring it in

Five steps, all at boot.

Merge the schema into your boot set, next to the others. It adds one
table, `rastrillo_outbox`.

```go
var BootSchema = migrate.Merge(sessions.Schema, outbox.Schema, Schema)
```

Open a box over your database, with the `background.Group` that runs
your other background work:

```go
box, err := outbox.New(database, outbox.Config{Background: group})
```

Say what you send. For mail there is a ready-made kind. For anything
else, `Register` a kind with a `Send` function:

```go
mails := outbox.Mail(box, sender)

hooks := outbox.Register(box, outbox.Kind[Hook]{
	Name: "webhook",
	Send: func(ctx context.Context, item outbox.Item[Hook]) error {
		return post(ctx, item.Payload)
	},
})
```

Start the drain, after migrations have run:

```go
if err := box.Start(ctx); err != nil {
	return err
}
```

`Start` returns without waiting for its first pass. That pass delivers
whatever came due while the app was down; later passes keep running
until the group stops.

Last, tell `Serve` about it, so that a sleeping instance wakes when
something comes due:

```go
options.NextDue = box.NextDue
options.NextDueChanged = box.Changed()
```

If your app already has its own next due time, combine the two with
`rastrillo.EarliestDue(box.NextDue, reminders.Next)`.

## Enqueueing

Enqueue inside `box.Transaction`, with the rest of your change:

```go
err := box.Transaction(ctx, func(tx *gorm.DB) error {
	if err := tx.Create(&order).Error; err != nil {
		return err
	}
	_, err := mails.Enqueue(tx, "receipt-"+order.ID, outbox.Message{
		To:      order.Email,
		Subject: "Your receipt",
		Body:    receipt(order),
	}, outbox.Owner(order.Subject))
	return err
})
```

If the transaction rolls back, so does the email. If it commits, the
drain is told at once.

The key, `"receipt-"+order.ID` here, is unique within its kind.
Enqueueing a key that is already there does nothing and returns
`created == false`, so you can retry a whole operation without adding
a second row while that key exists. Choose a key that names the thing being sent, not the moment.

`outbox.At(t)` delays the first send until `t`. It can be at most
`carlos.MaxAhead` from now.

## When the outcome is unknown

Most failures are plain. The server said no, or the network was down.
The outbox waits and tries again: after 1 minute, 5 minutes, 30 minutes,
2 hours and 8 hours, then it gives up and marks the item `failed`. You
can change the waits and the limit on the kind.

Some failures leave you not knowing. The connection dropped after the
message was written. Did it arrive? You have to choose what to do, per
kind, with `Uncertain`:

- `Hold` (the default) parks the item as `held` for a person to look at.
  Choose it when a duplicate is worse than a miss: a payment, a message
  to a customer, a webhook that is not safe to repeat.
- `Resend` sends it again like any other failure. Choose it when the
  receiver ignores repeats, or a repeat is harmless.

`Hold` is the default because a held item can be sent later by a person
who has checked, and a duplicate cannot be taken back.

The same choice covers a send cut off by a crash or a deploy, and a
`Send` that panics. Your `Send` can also say what happened: return
`outbox.Permanent(err)` to fail at once, `outbox.Uncertain(err)` when
it does not know, `outbox.RetryAfter(wait, err)` when the other side
said when to come back, `outbox.Pause(wait, err)` to stop sending that
kind for a while, or `outbox.Skip(reason)` when the item no longer needs
sending. The [reference](/docs/reference/outbox) has the full table.

## Personal data

If the payload holds personal data, pass `outbox.Owner(subject)` when
you enqueue, with the same session `Subject` you use everywhere else.
This release records who owns each row and how to erase it, ready for
erasure; it does not erase rows yet. When erasure comes, that person's
outbox rows go with them. A row with no owner is invisible to erasure,
so an email address in the payload of an ownerless row stays.

The payload is stored as JSON and the list never shows it. Keep out of
it anything the receiver does not need.

## Seeing held and failed work

Mount the outbox's operations beside your own:

```go
ops := append(myOperations, box.Operations(isOperator)...)
```

You pass them to `api.Operations` and `mcp.New`. They add `outbox.list`,
`outbox.retry` and `outbox.cancel`, so a person or an agent can see
what is held or failed, send it again, or cancel it.

`isOperator` is yours to write. The outbox holds every user's mail, and
only you know who may see that. Return an `op.Forbidden` to refuse
someone. `Operations(nil)` panics.

## While the app sleeps

On CARLOS, an idle instance hibernates. The outbox covers that:

- Work due later wakes the instance when it comes due. `Serve` tells the
  platform the next due time, and the platform wakes the instance for
  it, with no request and without keeping it awake in between.
- A send cut off by a sleep or a crash is handled by the kind's
  `Uncertain` choice once its lease runs out. That can be after the next
  start, when a later pass finds it.
- Work that came due while the instance was off is delivered by
  `Start`'s first pass.

One case has to wait for the next request. If a request enqueues
something while the instance is already shutting down, the platform may
not have been told. That item is late. It is never lost.

Off CARLOS nothing is asked, and a timer in the app does the job.

## Rolling out a new version

During an overlap swap, two versions of your app share one database for
a while. Each drains only the kinds it registered, so an item for a kind
the old version does not know waits, queued, for the new one. A kind you
remove from the code leaves its rows waiting for a person. The list
shows them with `handled` false. If a send of that kind was cut off, its
item becomes `held` once its lease runs out, so a person can cancel it.

The payload shape is your concern, as with any table. If a kind's
payload changes, keep reading the old shape until the old rows are gone.
A payload that no longer decodes fails the item, and `last_error` says
so.

## Testing

`box.Drain(ctx)` runs one pass and returns, so a test can enqueue, drain
and read the table.
