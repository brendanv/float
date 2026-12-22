# internal/notify

Pushes float's errors to an ntfy server. Off while `[notifications].topic` in `config.toml` is empty.

- `ntfy.go` — `Validate`, `ServerURL` and `Send` (one JSON publish; redirects are errors, because following one would drop the message).
- `notifier.go` — `Notifier.Run` consumes `internal/logstream` entries, so anything logged at Error is a candidate. Settings are read per entry and apply without a restart.

## What is sent

- Entries marked `slogctx.Unattended()`: background jobs, or a problem in a request that still succeeds (e.g. a failed snapshot commit). **New background work should put `slogctx.Unattended()` on its logger and log failures at Error**, otherwise nobody is notified.
- With `include_request_errors`, also failed requests: for unary RPCs the logging interceptor's `request failed` entry when its code is a server fault (not bad input, auth failures or cancellations); for streaming RPCs, which have no interceptor entry, the handler's own error log.

Errors within 5 seconds are grouped into one notification. An error already sent stays quiet for 24 hours (in memory). For unattended errors the cooldown key ignores the error text, since Stripe's contains a per-request ID.

Error text can quote journal content and ntfy.sh topics are readable by anyone who knows the name, so it is only sent with `include_details`. A failed send is logged at Warn, never Error, so it can't notify about itself.
