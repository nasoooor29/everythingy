# Indexery

A file indexer built primarily for Linux, written in Go with LMDB for persistent
storage and Fyne for the desktop GUI. Windows support is a secondary goal;
macOS is out of scope.

Indexery is intended to provide fast filename and path search across local
drives, keep its index updated through filesystem events, and use little memory.

The desktop GUI is deferred until the core indexer, search, sorting, filesystem
updates, and performance requirements are complete and validated.

## Requirements

- Search for text anywhere in a filename or full path.
- Sort search results quickly by filename or full path.
- Update the index from filesystem events.
- Index at least **5 million files in under 4 seconds**, using **less than
  5 GB of memory**.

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
filesystem notifications or scheduled intervals. Filename and full-path
substring search are available from the CLI. The performance figures above
remain requirements, not measured results.

## Build and run

Install Go and a C compiler (LMDB is bundled with its Go binding and uses cgo).

```sh
go build -o bin/indexery ./cmd/indexery
# Scan once, or run continuously and monitor changes:
./bin/indexery index --config "$PWD/config.example.yaml"
./bin/indexery daemon --config "$PWD/config.example.yaml"
# Search filenames or paths, optionally filtering and sorting:
./bin/indexery search config
./bin/indexery search 'projects/config' --search-by path
./bin/indexery search config --ext yaml --sort name --reverse
./bin/indexery status
./bin/indexery config generate --path ./config.yaml
./bin/indexery --help
go test ./...
```

Commands are `search [query]`, `index`, `daemon`, `status`, and `config generate`.
An omitted search query matches all indexed paths. `--config` selects a config
file for any command; `config generate --path` is an alternative for generation.
Generation creates a missing file and preserves an existing one. Running
`indexery` without a command still starts the daemon. Cobra also provides `help`
and shell `completion` commands. Use `indexery <command> --help` for details.

Existing single-dash flags remain supported for scripts: `-once` maps to
`index`, `-search QUERY` to `search QUERY`, `-status` to `status`, and no
operation flag starts the daemon. Existing `-config`, `-search-by`, `-sort`,
`-reverse`, and `-ext` options continue to work in that legacy form. New
commands use double-dash options.

Write your own config using [config.example.yaml](config.example.yaml) as a
reference. Without `--config`, the CLI reads
`$XDG_CONFIG_HOME/indexery/config.yaml`, or `~/.config/indexery/config.yaml`.
A missing config is created automatically at the default location or the path
passed to `--config`, including its parent directories. It is filled from Linux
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
The CLI keeps existing config files as written. It creates the configured
database and parent directories if necessary.

## Configuration

`index.database` and a `volumes` list are required. Set `volumes: []` to remove
all roots. Use absolute paths or `~/` paths relative to your home directory.
The indexer accepts nested roots and rejects unknown YAML keys, duplicate roots,
and invalid values.

| Setting | Default / behavior |
| --- | --- |
| `index.cache_mb` | `0`: OS-managed LMDB caching. Nonnegative values are accepted; positive values currently produce a warning and do not enforce a cache or memory limit. |
| `filesystem` | Omit to detect from Linux mount information when running the CLI. An explicit filesystem name is preserved. Unavailable paths report unknown; config validation does not require mounted drives. |
| `scanner` | `auto`; also accepts `directory` and explicit `mft`. Never automatically selects `mft` at this stage. |
| `monitor` | `fanotify`; also accepts `scheduled`. |
| `cross_mounts` | `false`. |
| `exclude` | Empty list of absolute paths. |
| `interval` | `24h`. Each volume uses its own interval for full scans. Values use Go duration syntax, for example `48h` or `30m`. |
| `workers` | `1` when omitted or zero; negative values are rejected. |
| `skip_if_unmounted` | `false`. |

`auto` and `directory` use directory traversal. Explicit `mft` returns an error.
The Linux `fanotify` setting uses recursive inotify watches to update files and
directory trees as they change. Full scans run at startup, on each volume's own
interval, and after watch loss or queue overflow. They also recover changes
missed by the watcher. Unreadable directories are reported and skipped; their previous records are retained.
Other failed scans keep the previous records, and the daemon retries traversal and watch errors.

The daemon reloads edits to its configuration file and purges records for
removed roots. An invalid edit leaves the active settings in effect. Restart
the daemon to change `index.database`. Unavailable roots keep their records and
search appends an `[offline]` marker to matching paths. Reconnection triggers a
scan. The daemon remembers previously mounted roots, and `skip_if_unmounted`
requires a mount even on the first scan.

Full scans print start, periodic progress, and completion messages with entry
counts. `status` reads the last committed state and count for each configured
root, including directories. It does not show an in-progress transaction;
overlapping roots count their shared entries separately. An older database may
show `unknown` for a root until its next scan records its status.

`cross_mounts: false` excludes nested mount points. The index includes symlink
paths without traversing their targets. The database, lock file, and search
snapshot files are excluded from indexing and event processing.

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
and a refresh is needed after index changes. Use `--search-by name` (the default)
to match filenames or `--search-by path` to match full paths. Search results
default to path order; `--sort name` and `--sort extension` select other orders, and `--reverse`
reverses the order. `--ext` filters extensions case-insensitively, with or
without the leading dot. Sorting and deduplication hold matching paths in memory,
so broad searches can use substantial memory. An accelerated search index remains
future work.
