# A single listener observation

This is an optional instrument for an isolated GARM canary. The PR check
applies it after testing and building the ordinary patched tree. The
release series, scheduled updater and both release binaries exclude it.
The check runs on GitHub-hosted Linux and never contacts a live listener.

On 12 December, a read of 2,181 existing GARM journal rows between 15:06
and 16:06 UTC counted 63 assignment messages and no visible offer or
acquisition result. AcquireJobs results normally use debug logging.
Those counts cannot establish how the broker delivered the work.

## Bounds

Use a separate reviewed launch through CIFAST on an isolated set, never a
second listener on a serving set. The seat must bind the controller,
process invocation, exact applied tree, native set identity, and output
custody before launch. Disable process auto-restart for this observation.
Do not start a canary if an ordinary service could inherit its environment.

The optional listener patch and the two Go files are a unit. The selector
CIFAST_OBSERVE_SET must be the exact decimal local set ID and forge ID
separated by a colon. An unset or unmatched selector produces no records.
Only the first matching session in the process can start the observation.
A reconnect consumes no new budget. The instrument observes up to 32
deliveries beginning in the first five minutes of that session. An
in-flight delivery finishing outside that window is marked incomplete.
There is no timer, retry, extra API call, persistence layer or change to
the acquisition list. The operator bounds the process lifetime separately.

Each completed handler emits one structured log message with the marker
'cifast offer observation' and a v1 JSON field of at most 2,048 bytes.
Keep only this field and the trusted invocation identity. Use integer
nanoseconds throughout. The session value is a local start timestamp.
Never export the native session or queue connection details.

## Reading the evidence

1. Check one invocation, set pair and session. Require consecutive sequence
   numbers beginning at one, ordered clocks and positive message IDs.
   Preserve array order and duplicate deliveries. Discard conclusions on
   any gap, missing read, mixed identity or uncertain acknowledgement.
   At most eight jobs or request IDs fit in each array.
2. Join each offer to its job UUID and positive request ID. Compare the
   proposed IDs with the actual successful AcquireJobs return from that
   handler. Null and an observed empty list differ. A recorded job, a
   proposed ID and a separate JobAssigned event each fall short of proving
   acquisition. The native client exposes decoded IDs, not a wire receipt.
3. Require both cursor persistence and successful DeleteMessage before
   counting a later, distinct delivery of the same job and request as a
   possible reoffer. A retry of the original message proves nothing about
   redelivery after acknowledgement. Check whether a release still made
   progress across the interval.
4. An observed subset can reflect another listener winning the job.
   This observer never intentionally withholds a request. No result here
   alone authorizes enforcement. If offers are absent or deliberate
   deferral remains unproven, keep the controller in shadow mode.

The hosted test replays the outbox capture of assignment, start and
completion. That capture lacks offer and acquisition data. The selector
test uses the local and forge IDs from the 15:12 CIFAST placement sample
only to test routing. Neither fixture establishes a live canary result.
