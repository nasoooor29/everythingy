# Requirements

## Purpose

Build a fast, low-memory file indexer for Linux that searches files across local
drives and maintains its index using filesystem events.

## Technology choices

- Implement the application in Go.
- Use LMDB for persistent index storage.
- Build the desktop GUI with Fyne in Go.

## Development priority

- Complete and validate the core indexer, search, sorting, filesystem updates,
  and performance requirements before starting desktop GUI development.
- The Fyne desktop GUI is deferred until that work is done.

## Platform support

- Linux is the primary supported platform and development priority.
- Windows support is a secondary goal, not a first-release requirement.
- macOS support is out of scope.

## Indexing

- Index filenames and paths across configured local filesystems and drives.
- Keep the index updated as files and directories are created, deleted, renamed,
  or moved, using filesystem events.
- Support a minimum dataset of **5,000,000 files**.

## Search and sorting

- Search partial filenames, including substrings in the middle of a name.
- For example, searching for `comf` should match `comfy`,
  `my_comfy_config.json`, and `comfyui-backup`.
- Provide fast sorting of search results by filename and full path.
- Support partial-name filtering together with the selected sort order.

## Performance requirements

- Index **at least 5,000,000 files in less than 4 seconds**.
- Keep memory usage **below 500 MB**.
- Provide fast interactive search and sorting; numerical latency targets have
  not yet been specified.

These are required targets, not achieved or verified performance claims.
Benchmark reports must state whether indexing time includes filesystem traversal
and durable database writes, whether caches are warm or cold, and how memory is
measured. Go heap measurements alone do not account for LMDB's native allocations
and resident memory-mapped pages.
