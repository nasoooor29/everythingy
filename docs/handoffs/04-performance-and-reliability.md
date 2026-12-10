# 4. Performance and reliability validation

Run a repeatable Linux benchmark on at least 5 million files and resolve bottlenecks until indexing takes under 4 seconds and memory usage stays below 500 MB. Record hardware and filesystem details, cache state, traversal and durable write timing, and peak process RSS. Measure search and sort latency on the same dataset and exercise file changes during scans, event overflow, and recovery after restart.

**Done when** benchmark results demonstrate the indexing and memory targets, search and sort latency are recorded, and the live-update recovery checks pass. This is the gate for starting the GUI.
