# Indexery

A file indexer built primarily for Linux, written in Go with LMDB for persistent
storage and Fyne for the desktop GUI. Windows support is a secondary goal;
macOS is out of scope.

Indexery is intended to provide fast filename and path search across local
drives, keep its index updated through filesystem events, and use little memory.

The desktop GUI is deferred until the core indexer, search, sorting, filesystem
updates, and performance requirements are complete and validated.

## Requirements

- Search partial filenames, including text anywhere within a name.
- Sort search results quickly by filename or full path.
- Update the index from filesystem events.
- Index at least **5 million files in under 4 seconds**, using **less than
  500 MB of memory**.

See [the requirements document](docs/requirements.md) for the project scope and
performance targets.

## Technology

- Language: Go
- Database: LMDB
- Desktop GUI: Fyne (Go)
- Primary platform: Linux
- Secondary platform goal: Windows

## Status

The Linux CLI scans configured volumes into LMDB and reconciles them after
filesystem notifications or scheduled intervals. Filename substring search is
available from the CLI. The performance figures above remain requirements,
not measured results.

## Build and run

Install Go and a C compiler (LMDB is bundled with its Go binding and uses cgo).

```sh
go build -o bin/indexery ./cmd/indexery
./bin/indexery -config "$PWD/config.example.yaml"
# Or scan once and exit:
./bin/indexery -once -config "$PWD/config.example.yaml"
# Search indexed filenames (case-insensitive):
./bin/indexery -search config
go test ./...
```

Write your own config using [config.example.yaml](config.example.yaml) as a
reference. Without `-config`, the CLI reads
`$XDG_CONFIG_HOME/indexery/config.yaml`, or `~/.config/indexery/config.yaml`.
A missing config is created automatically at the default location or the path
passed to `-config`, including its parent directories. It is filled from Linux
mount information with `/`, mounted block-backed storage (including Btrfs
subvolumes), and network shares such as CIFS and NFS, with their filesystem names.
Virtual filesystems, container overlays other than `/`, and loop-device images
are omitted. Unmounted drives are not discovered or mounted.
Every discovered volume uses `scanner: auto`, `monitor: fanotify`, one worker,
and `cross_mounts: false`; non-root mounts also set `skip_if_unmounted: true`.
Default-valued settings are omitted from the generated YAML and applied when
loading it. The file keeps the required database path, detected paths and
filesystems, root exclusions, and non-root `skip_if_unmounted: true` overrides.
The root retains exclusions for virtual, temporary, and external mount directories;
external volumes are separate roots. Change scanner or monitor settings yourself
as needed, including `mft` or scheduled monitoring for network shares.
Existing configs are never overwritten or automatically refreshed,
including invalid ones. Running the CLI then creates the configured database and
parent directories if necessary.

## Configuration

`index.database` and at least one `volumes[].path` are required. Paths inside the
config must be absolute or start with `~/`; the latter expands to the current
user's home directory. Unknown YAML keys, duplicate roots, and invalid values
are rejected. Nested roots are allowed.

| Setting | Default / behavior |
| --- | --- |
| `index.cache_mb` | `0`: OS-managed LMDB caching. Nonnegative values are accepted; positive values currently produce a warning and do not enforce a cache or memory limit. |
| `filesystem` | Omit to detect from Linux mount information when running the CLI. An explicit filesystem name is preserved. Unavailable paths report unknown; config validation does not require mounted drives. |
| `scanner` | `auto`; also accepts `directory` and explicit `mft`. Never automatically selects `mft` at this stage. |
| `monitor` | `fanotify`; also accepts `scheduled`. |
| `cross_mounts` | `false`. |
| `exclude` | Empty list of absolute paths. |
| `interval` | Required and positive for `scheduled`, e.g. `48h` or `30m`. Uses Go duration syntax, so write `48h`, not `2d`. |
| `workers` | `1` when omitted or zero; negative values are rejected. |
| `skip_if_unmounted` | `false`. |

`auto` and `directory` use directory traversal; `mft` currently returns an error.
On Linux the `fanotify` setting currently uses recursive inotify watches; watch
limits or permissions can prevent monitoring, in which case the process reports
an error. The index is reconciled on startup and after notifications (including
queue overflow). Scheduled volumes are reconciled at their configured interval.
Every notification currently triggers a full reconciliation, and events on a
busy tree can therefore cause substantial work. `cross_mounts: false` excludes
nested mount points; `skip_if_unmounted` retains the previous index for a root
that is not a mount point. Excluded paths and the database and lock files are not
indexed. Symlinks are indexed but not followed. The process exits on traversal or
watch errors instead of treating inaccessible files as deleted.

Filesystem detection reports the kernel's name (for example `ntfs3` or
`fuseblk`) without guessing a scanner.

The LMDB database is a file at `index.database`, with an adjacent `-lock` file.
New database files use mode `0600` and new directories use `0700`. The initial
map size is 1 GiB of virtual address space, not a RAM reservation or memory cap;
the indexer grows it when needed.

## Indexing benchmarks

Run `go test ./internal/indexer -run '^$' -bench 'Benchmark(Traversal|Scan|Write)$'`
to measure directory traversal, a complete traversal plus durable LMDB writes,
and batched LMDB writes separately. On an AMD Ryzen 7 7700, a warm-cache run
with 10,000 empty files took 2.83 ms for single-threaded traversal and 10.70 ms
for a full scan with four workers. A transaction writing 1,000 existing paths
took 0.232 ms. These microbenchmarks do not measure cold-cache behavior or peak
RSS, and do not establish the five-million-file performance target.

For a repeatable query baseline against an existing index, run:

```sh
INDEXERY_LOAD_DATABASE="$HOME/.local/share/indexery/index.db" \
  go test ./internal/indexer -run '^TestQueryLoad$' -count=1 -v
```

The opt-in test runs 30 filename substring queries using the same search path as
the CLI. It reports median, p95 and maximum latency, total CPU time, average
CPU use as a percentage of one core, and peak process RSS. The process RSS peak
covers snapshot preparation too; repeated queries generally use warm caches.
This does not benchmark result sorting or concurrent users.

Search builds a private `index.db-search` snapshot beside the LMDB file on the
first query and refreshes it when the index changes. Snapshot preparation scans
LMDB once; subsequent searches stream the snapshot with bounded buffers instead
of mapping the whole database. The snapshot occupies extra disk space and Linux
may cache its pages outside the process RSS. Each search is still a linear scan,
and a refresh is needed after index changes. Search output follows index order;
sorting and an accelerated search index remain future work.
