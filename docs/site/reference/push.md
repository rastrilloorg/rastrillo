# 🤖 push

`amadan.net/rastrillo/rastrillo/push`

The client for CARLOS platform push submission. An app on CARLOS holds no APNs key. It hands each notification to the platform's `POST /v1/push` on its own control socket, and the platform sends it to Apple.

## Choose the transport

```go
sender, err := push.FromCarlos(os.Getenv)
if err != nil {
	log.Fatal(err)
}
if sender == nil {
	sender = push.Logged{Logger: logger} // or your own transport
}
```

`FromCarlos` returns `Submit` when `CarlosPushEnv` (`CARLOS_PUSH`) is `submit`, and `(nil, nil)` otherwise. Under `submit` it needs `CARLOS_CONTROL_SOCKET` and `CARLOS_ADMIN_TOKEN`, and an error names the one that is missing, never its value. `Submit(socket, token)` reads `CARLOS_ADMIN_TOKEN` on every send when `token` is empty.

## Send

```go
result, err := sender.Send(ctx, push.Notification{
	Token:       deviceToken,
	Environment: "production",
	Topic:       "net.example.app",
	PushType:    "alert",
	Priority:    10,
	Payload:     []byte(`{"aps":{"alert":"Hello"}}`),
})
```

`Sender` is the one method, `Send`. `Notification` carries `ID` (a lowercase UUID, sent as `apns-id`), `Token` (hex), `Environment`, `Topic`, `PushType` (`alert`, `background` or `liveactivity`), `Priority` (5 or 10), `CollapseID`, `Expiration` and `Payload` (a JSON object, at most 4096 bytes compacted).

`Send` refuses a bad notification before any request: an empty, odd-length, non-hex or over-1024-character token; a topic that is not a bundle ID (dot-separated letters, digits and hyphens), or that disagrees with the push type (a `liveactivity` push goes to a topic ending `.push-type.liveactivity`, and no other does); a priority that is not 5 or 10; a background push at 10; a collapse id over 64 bytes; an id that is not a lowercase UUID; an environment that is not `production` or `development`; a payload that is not a JSON object or is too large.

## The answer

`Result` is Apple's answer: `Status`, `APNsID`, `Reason` and `Timestamp`. A non-200 `Status` is not an error. `Result.Delivered` reports a 200. `Result.Gone` reports a token to forget: a 410, or a 400 with `BadDeviceToken` or `DeviceTokenNotForTopic`.

`Send` returns a `RefusalError` when the platform refuses: `Status`, `Code` and `RetryAfter`. `RefusalError.Temporary` is true and `RefusalError.Error` names the status and code for a 429 and a 503. The codes are `CodeBadRequest`, `CodePayloadTooLarge`, `CodeTopicNotAllowed`, `CodeEnvironmentNotArmed`, `CodePaused`, `CodeRate`, `CodePusherUnavailable` and `CodeAPNsUnavailable`. A 401 carries no code. `ErrUnconfirmed` is a 200 without Apple's status: the push may have gone, so check before sending again.

## Retries

`Submit` takes `Option`s. `Submit(socket, token, push.NoRetry())` makes a platform 503 final, for an app whose own queue retries: the `RefusalError` and its `RetryAfter` come straight back. Otherwise a platform 503 is tried again at most twice, after its `Retry-After` (one second when it names none), and only when the wait fits before the context's deadline. Without a deadline a send gets 30 seconds. A 429 is never retried, and neither is any answer from Apple, a 500 or 503 included. Apple asks for 15 minutes before a retry of its 5xx, and that decision belongs to your queue. At most four requests are in flight per process.

## Logging

No device token and no payload byte is ever logged, put in an error or panicked with. `Logged` is a `Sender` for development, and `Logged.Send` does this: it logs the id, topic, push type, priority, environment, collapse id and payload size, and answers `Result{Status: 200, APNsID: n.ID}`.
