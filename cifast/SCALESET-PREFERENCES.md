# Scale-set capacity order

The capacity order is configured in GARM's own `config.toml` as
`[[capacity_tier]]` sections; the format and the rules are in
`doc/configuration.md`. There is no separate settings file any more. Without
any section GARM advertises exactly what it always advertised.

What the order does, in one paragraph: a scale set listed in a later tier
advertises only the jobs already assigned to it while an earlier tier of the
same class still has a free place, so new work flows to the preferred sets
first. When the earlier tiers are full, closed, silent or without figures the
set opens fully. An assigned job that no runner takes for longer than the
class's `no_taker_seconds` opens every tier, because that is the deadlock
shape. A set with an `open_every` entry opens for one poll each time the
interval passes even while soft-closed, for the jobs only it can take. Every
transition is logged with its reason and the broker's job counts, so the log
alone shows whether the order is working.

Operational notes:

- Names in the tiers are exact scale set names. One name in two classes is a
  configuration error; a name no scale set matches is a startup warning; a
  name that exists twice in the installation fails its class open.
- The order is one shared calculation across all of GARM, so organisation
  and repository sets of one class order against each other.
- Changes count at the next poll at the latest; a report that changes a
  set's advertised number cancels the in-flight long poll and the new number
  goes out at once.
