# Performance spec

These rules guard the costs and behavior of shipped relay optimizations, not the settings used to achieve them. Retuning is allowed within the stated budgets. Changing a rule or its budget requires a Before / After table in the PR description.

## Ingestion and startup

- By default, the main queue delivers a burst of 2,000 records in at most two batches and flushes a lone record within five seconds.
- TCP input admits at most 256 MiB of pending batches by default.
- Copying 128 short input lines into a fresh 64 KiB arena needs one allocation.
- Reading 128 plaintext points from one TCP buffer refreshes the deadline once per socket read, not once per point.
- An input batch queue with a 0-second flush period starts zero periodic flush goroutines.
- Buffered UDP input reuses one 64 KiB read buffer across datagrams.
- With default ingress rate limiting enabled, a 4,096-point TCP burst before the first tick makes one to five limiter calls, the accounting window spans at least five periodic checks, and denied readers retry at most ten times per second.
- Before the first rate-limit tick, 256 plaintext points with a 127-record threshold make two limiter calls.
- Kubernetes discovery runs one initial scan before the first poll or jitter.
- By default, Kubernetes discovery schedules at most three polls per minute, with nonoverlapping jitter windows and at most 40 seconds between scans when scan time is negligible.
- Default log sampling keeps the first entry and at most 20 entries per burst of 10,000 identical entries in consecutive one-second windows.

## Routing and records

- Default batch routing keeps at least one worker and uses at most half of the available Go processors when more than one is available.
- A parsed plaintext point needs at most two allocations, including the returned record and its serialized bytes.
- Normalizing an already canonical metric path needs zero allocations.
- A batch of two routed plaintext records shares one receive timestamp.
- A literal glob and a rejected regexp prefilter candidate each need zero regexp evaluations.
- Building a prefix trie with one branch for each byte takes at most one allocation per branch plus one for the root.
- The optional route cache stays within its configured 64 KiB budget under unique-name churn.

## TCP output

- A drained plaintext host queue holds at most four reusable chunks of 256 records each.
- A buffered TCP batch of two small records sets one write deadline and makes one transport write when flushed.
- A healthy first TCP dial uses zero reconnect jitter samples, even with jitter enabled.
- With TCP reconnect jitter enabled, the first warm retry can be spread across at least 100 ms and adds no more than 400 ms of delay.
- With default TCP output settings, reusing a healthy connection after 24 hours idle makes no new dial.
- Default plaintext TCP compression sends a 1 MiB batch of repeated points in at most four writes and at most half the plaintext byte count.
- After warmup, encoding a buffered TCP batch of 100 points into zstd frames needs zero allocations.
- Adding one healthy sticky host moves zero names between existing hosts.

## Binary stream output

- By default, stream output targets at most 4,096 rows and 1 MiB of plaintext per frame and flushes sparse traffic within one second.
- Without an explicit stream frame target, LB and sticky outputs retain no more plaintext per replay batch than the configured TCP buffer or 4 KiB when unbuffered.
- By default, stream output reserves at most 1 GiB for shared names and socket dictionaries combined, at most half for sockets, and fits the default input dictionary's byte and name limits.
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

- Default stream input bounds accounted state at 3 GiB total, with one reader's dictionary and route allowances together using at most one-sixteenth of that budget.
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
- Reload skips explicit collections on a 32 MiB live heap and, on a 144 MiB live heap, collects before and after successor startup and again after 8 to 16 MiB of retired reader state is released.
- Two releases totaling 99 bytes and a third taking the total past a 100-byte collection threshold trigger one memory collection.
- Retiring stream readers trigger at most five batch memory collections, plus one final collection.
