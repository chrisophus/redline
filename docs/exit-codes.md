# Exit codes

`redline` exits 0 when the command did its job and 1 for any other error.
Two more codes are for a model provider's answer that a caller can act on
without reading the message.

## 3: usage limit

The account or API key has no usage left. Examples are Anthropic's 400
"You have reached your specified API usage limits", a 429 that says the quota
or billing limit is reached, and `insufficient_quota` on the OpenAI wire.
Redline does not retry it.

A caller should stop sending reviews to this provider and key. Running the
next pull request fails the same way until a person raises the limit or it
resets. When the message says when access returns, the last line of stderr
repeats it:

```
redline: the provider's usage limit is reached; access returns 2027-01-01 00:00 UTC (anthropic, claude-sonnet-5)
```

## 4: rate limit or overload

The provider answered 429 (not a usage limit), 529 or 503 on every one of
Redline's three tries. Redline waits between tries, and follows `retry-after`
when the answer has one, up to a minute.

This one clears by itself. A caller should run the review again later, with
a growing delay, and can send other reviews meanwhile.

## The last line

For both codes the full provider answer is printed first, and the last line of
stderr is one short line that starts with the cause. It carries no advice about
flags, since another flag would not change the answer.

The cost ledger (`reviews.jsonl`) gets a row for such a run with
`providerClass` set to `usage-limit`, `rate-limit` or `overloaded`. The cost
statistics leave out those rows when the call was refused before it cost
anything.

A usage limit or rate limit that hits only the checking pass (the ruling or the
lookups) does not fail the review, so it does not change the exit code.
