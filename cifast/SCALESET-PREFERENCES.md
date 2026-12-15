# Scale-set preference

GARM reads the optional `scale-set-preferences.json` beside its configured
`config.toml` at startup. Cifast owns the file. Override its path with
`default.scale_set_preference_file` when needed. Missing, invalid, or mismatched
configuration leaves normal capacity in place.

For the first window, configure these two rows.

```json
{"scale_sets":[
  {"id":26,"name":"webclip-org","priority":1},
  {"id":33,"name":"ci7550-shared","priority":3,"label_routed_only":true}
]}
```

After the canary, Claw can cover ci7550 with priority 2. Claw also has
`avx512`, `claw` and `claw-rust`, so Webclip cannot suppress it. MacDad
uses separate labels. Priority applies only within a forge entity and runner
group. The preferred enabled set must contain every overflow label. Both
database ID and name must match. Only rows with `label_routed_only: true`
can be suppressed. GARM adds the set name as a label, so record the workflow
name-routing check before attesting that an overflow set has no such consumers.

GitHub receives an absolute maximum. When a preferred listener has room,
the overflow listener advertises its own broker-reported assigned count.
A zero header freezes a known-idle overflow listener. Missing statistics for
either side, a missing preferred match, or full preferred sets restore the
configured maximum. A reduced request that fails retries at the normal
maximum using the same session. No database migration or provider field changes
are required.

At the deployed 158fe569 tree, the listener calls GetMessage from
`workers/scaleset/scaleset_listener.go` at lines 286–287, and
`util/github/scalesets/message_sessions.go` sets the capacity header. The
preference watches session statistics and ends only a pending request whose
advertisement needs to change. The message cursor and session are retained.

The two-job canary should show the first assignment on Webclip and overflow
when Webclip is full. Check that the zero-header listener keeps its session,
then accepts an assignment after its advertisement is restored. The source
and tests prove the value GARM sends. Actual assignment is observed in the
controller journal during the seat's window.

Build the patched a83f9962 candidate through the existing CIFAST upstream update
workflow. Its prerelease contains `garm`, `garm-cli`, `SHA256SUMS`, and the
manifest binding the patch and applied tree.

The a83f9962 candidate includes upstream usable-runner accounting in
workers/scaleset/scaleset.go and its scale-down tests. The series skips
0006 on this base. Keep the archived patch for the deployed base.
Upstream counts runners being deleted against the maximum while excluding
them from available capacity. The preference in 0007 remains separate.
