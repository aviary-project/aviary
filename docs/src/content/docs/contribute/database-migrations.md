---
title: Database migrations
description: The rules for changing the schema of the Supervisor's database.
---

Numbered migrations in `supervisor/internal/store/migrations` change the schema of
the database. They are written for [goose](https://github.com/pressly/goose).
During an upgrade, the new version migrates the database while the previous one
still uses it.

## Rules

1. **Never change a released migration.** Add a new one with the next number. You
   can still change a migration that only release candidates had.
2. **Only add.** The Supervisors of the previous version have to work on the new
   schema. New tables, new indexes, and new columns that are nullable or have a
   default are safe.
3. **Remove in two versions.** Dropping or renaming a column or a table, or
   tightening a constraint, breaks Supervisors that still use the old form.
   - In the first version, add the new form and stop using the old one.
   - In a later version, remove the old form. In the same migration, run
     `update schema_floor set version = <version>;` with the schema version of the
     first one. Older Supervisors then refuse to start on this database.
4. **Write the Down part.** It undoes the Up part, including a raised
   `schema_floor`. The tests run every migration in both directions.
5. **Keep it quick.** An upgrade waits for its migrations. Move the data of a large
   table in batches, outside the migration.
6. **Do not wait for locks.** A schema change that waits for a lock blocks all
   queries on its table.
   - Start a migration that changes a table in use with
     `set local lock_timeout = '5s';`. It then fails, and can run again.
   - Create an index on such a table with `create index concurrently`, in a
     migration marked `-- +goose NO TRANSACTION`.
7. **Name no schema.** The connection selects the schema of the Supervisor. Agent
   Substrate has its own in the same database.
8. **Add none to a patch version**, so that people can
   [roll back](../operate/upgrades.md#roll-back) between patch versions.

## Queries

Most queries are in `supervisor/internal/store/queries.sql`. After adding a
migration or changing a query there, run `make sqlc` and commit the code that it
generates. `make lint` checks that it is up to date.

Nothing checks the other queries of the package against the schema. If you change
a column or a table, search the package for its name.
