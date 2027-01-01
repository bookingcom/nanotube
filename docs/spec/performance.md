# Performance spec

These rules guard shipped relay optimizations and the runtime limits that keep their cost bounded. Changing a rule or its budget requires a Before / After table in the PR description.

## Ingestion and startup

- The main queue defaults to a 1,000-record batch target and a 5-second flush tick.
- TCP input admits at most 256 MiB of pending batches by default.
- Copying 128 short input lines into a fresh 64 KiB arena needs one allocation.
- Reading 128 plaintext points from one TCP buffer refreshes the deadline once per socket read, not once per point.
- An input batch queue with a 0-second flush period starts zero periodic flush goroutines.
- Buffered UDP input reuses one 64 KiB read buffer across datagrams.
- With ingress rate limiting enabled, the defaults use a 10-second window, 1-second checks, a 1,000-record threshold and 100 ms retries.
- Before the first rate-limit tick, 256 plaintext points with a 127-record threshold make two limiter calls.
- Kubernetes discovery runs one initial scan before the first poll or jitter.
- Kubernetes discovery defaults to 30-second polls with at most 10 seconds of jitter.
- Log sampling defaults to 10 initial entries and then every 1,000th entry per message and level in each 1-second window.

## Routing and records

- Eight available Go processors start four default batch routing workers.
- A parsed plaintext point needs at most two allocations, including the returned record and its serialized bytes.
- Normalizing an already canonical metric path needs zero allocations.
- A batch of two routed plaintext records shares one receive timestamp.
- A literal glob and a rejected regexp prefilter candidate each need zero regexp evaluations.
- Each prefix trie node uses a 256-entry direct lookup table.
- The optional route cache stays within its configured 64 KiB budget under unique-name churn.

## TCP output

- A drained plaintext host queue holds at most four reusable chunks of 256 records each.
- A buffered TCP batch of two small records sets one write deadline and makes one transport write when flushed.
- A healthy first TCP dial uses zero reconnect jitter samples, even with jitter enabled.
- Enabled TCP reconnect jitter uses a default minimum amplitude of 200 ms.
- The default TCP output connection refresh period is 0 seconds, so stale connection refresh is opt-in.
- Plaintext TCP compression defaults to the fastest zstd level and a 1 MiB frame target.
- After warmup, encoding a buffered TCP batch of 100 points into zstd frames needs zero allocations.
- Adding one healthy sticky host moves zero names between existing hosts.

## Binary stream output

- Stream output defaults to 4,096 rows or 1 MiB per frame and a 1-second flush period.
- An LB or sticky stream output with no configured TCP buffer defaults to a 4 KiB frame target.
- Each stream output defaults to 4,194,304 names, a 12 MiB local dictionary and a 64 MiB peer dictionary allowance.
- The relay defaults to a 1 GiB shared output dictionary budget, with at most half reserved for sockets.
- Five sockets requesting 128 MiB and 400 requesting 32 MiB receive 128 MiB and 32 MiB respectively under a 32 GiB relay budget.
- An empty 256 MiB shared name table allocates at most 2% of its budget.
- A full shared name table advances its eviction cursor zero times across 100 misses while all names are referenced.
- A known stream point with short decimal value and timestamp needs zero parsing allocations.
- For one million names and ten connections per host, stream pinning keeps every host-connection bucket within 25% of its expected load.
- A bound stream name reuses one retained output token across successive records.
- A typed route stages zero plaintext record objects in stream host queues.
- A two-slot host queue holding one plaintext record admits only one of two incoming typed points.
- Frame encoding keeps one workspace and at most four idle definition arenas per available Go processor.
- Stream output uses zero plaintext zstd encoders even when plaintext compression is enabled.

## Binary stream input

- Stream input defaults to 64 MiB of dictionary and 128 MiB of cached routes per connection, with a 3 GiB aggregate allowance.
- A stream client uses zero additional retained bytes for a frame rejected before buffer growth.
- With one shared decoder slot, 32 concurrent stream clients retain zero private zstd contexts.
- Another 500 stream clients binding a known name add zero bytes to its shared name storage.
- Stream input accepts a sender up to its 1 MiB peer dictionary limit without rejecting a frame.
- Stream input compiles one shared route for 60 bindings of three spellings of the same canonical name.
- A known stream ID reuses one compiled route until reset.
- A bound stream name entry occupies 80 bytes on a 64-bit build.
- A raw snapshot of 1,024 known names uses at most 16 allocations.

## Reload

- A streamed dictionary snapshot with a 4 KiB frame target writes at most 8 KiB at a time.
- A compressed stream delivers 200 points over one client connection through 12 handoffs.
- Input handoff does not wait for one blocked predecessor batch flush.
- Reload starts collecting at 64 MiB of live heap and batches releases at one-sixteenth of live heap with an 8 MiB floor.
- Two releases totaling 99 bytes and a third taking the total past a 100-byte collection threshold trigger one memory collection.
- Retiring stream readers trigger at most five batch memory collections, plus one final collection.
