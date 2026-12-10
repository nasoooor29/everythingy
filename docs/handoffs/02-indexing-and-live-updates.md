# 2. Initial indexing and live updates

Walk the configured roots with bounded goroutines and batch writes through a single LMDB writer. Feed filesystem events into a bounded Go channel so the indexer can apply changes. Handle creates, deletes, renames, moves, and new subdirectories. Reconcile on startup and after event overflow so the persistent index can recover missed changes, including changes during the initial scan. Benchmark traversal and database writes during this handoff so throughput bottlenecks surface early.

**Done when** a scan creates a persistent index and the index converges to the filesystem after live changes, restarts, and missed events.
