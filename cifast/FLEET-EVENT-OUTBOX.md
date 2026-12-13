# Fleet event outbox

The five-patch candidate for upstream `a83f9962` excludes this optional patch. The following contract describes builds with 0008 enabled.

The scale-set listener projects each received job batch into the outbox before running the handlers or acknowledging the broker message. A failed append leaves the message unacknowledged. An undecodable batch records a `job_message_gap` with its set, message ID and receipt time before the listener acknowledges it. The raw body stays outside the record. Redelivery of an identical job observation retains its first committed sequence. The event identity includes native phase, set, job, request and runner identities, native times, repository, labels and result. A later observation with more evidence is retained. If the broker omits a job ID, the event retains the message ID and position and leaves the job identity unknown.

Runner create, changed status and delete persist their events in the same DB transaction as the mutation, for both scale-set and pool runners. An address or heartbeat update with unchanged status emits no event. The event payload includes the set or pool identity, provider key, runner identity and state. It excludes instance metadata, JIT configuration, message-session credentials and raw payloads.

The additive migration creates `fleet_events` and `fleet_event_cursor` in the existing controller database. They have no foreign key to live rows and are outside the job-retention queries. The controller's SQLite connection syncs commits in WAL mode before it can acknowledge a broker message. The separate SQLite blob database keeps its existing connection mode.

## Read contract

Use a single read transaction to capture `stream_id` and `sequence` from the singleton cursor row. Read bounded pages from `fleet_events` ordered by `sequence`, strictly above the saved checkpoint and no higher than the captured sequence. Each row has an integer sequence and a versioned JSON payload. A committed sequence starts at one, advances without holes and consumes no number on rollback or an idempotent retry.

A consumer must retain its stream ID and last contiguous sequence, reject an unexpected stream or sequence rewind, and report any missing sequence. The database row's `recorded_at` is receipt time. The native fields carry their supplied times and omit absent timestamps. In particular, a missing queue time stays unknown. The provider key can be resolved to a host using the fleet's recorded provider mapping.

The outbox starts recording on activation. It has no evidence about earlier lifecycle changes or jobs that the broker never offered. The collector can establish a starting preimage with a live set/runner read at a known watermark. An already committed segment must survive replay before it can be used to advance a collector checkpoint.

## Proof

The offline fixture is a projection of one real job seen in all three phases in a retained GARM journal. It preserves the native job identity, assignment, runner assignment, finish and result fields from that job's retained DB row. Private repository, run and runner identities are omitted from this public fixture.

The replay test commits the first event, rolls back a later batch, reopens SQLite with the runtime WAL and FULL sync settings, and replays the captured batch twice. It checks ordered cursor reads, unchanged event bytes on redelivery, label enrichment and a missing queue time. The listener tests cover a failed append before acknowledgement and advancement after a decode gap is recorded. The runner test checks create, changed status and delete events, including no duplicate on an unchanged update or repeated deletion.

Deployment requires an independently verified consumer and archive policy with a storage floor. The job-retention worker does not prune this record. Qualify write latency with the controller's SQLite sync mode on the target disk before activating the new binary.
