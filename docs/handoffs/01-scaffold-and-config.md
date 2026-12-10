# 1. Scaffold and configuration

Set up the Go module, CLI entry point, LMDB integration, and configuration for the database location and index roots. Treat a mounted drive as a configurable root. Define the shared types for index records, search options, and progress as the first callers need them.

**Done when** the CLI builds on Linux, loads and validates its configuration, and can open and close the configured LMDB store.
