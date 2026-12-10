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

Planning stage. The performance figures above are requirements, not measured
results. No indexer or benchmark has been implemented yet.
