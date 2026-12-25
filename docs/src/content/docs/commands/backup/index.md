---
title: Backup Commands
description: Complete guide to Backup module commands and features
---
<!-- MANUALLY MAINTAINED: do not regenerate -->

# 📦 Backup Commands

**📦 Backup & Restore**

Backup and restore your group settings using these commands:

**Admin Commands:**
- /export - Export all group settings to a JSON file
- /export notes filters rules - Export specific modules only

**Creator Commands:**
- /import - Reply to a backup file to restore settings
- /import notes filters - Import only specific modules
- /reset - Reset all settings to default
- /reset warnings locks - Reset specific modules only

**Rate Limits:**
- Export: 1 per 5 minutes
- Import: 1 per 10 minutes
- Reset: 1 per hour


## Module Aliases

This module can be accessed using the following aliases:

- `export`
- `import`
- `reset`

## Supported Data

Backups cover 17 modules: admin, antiflood, antiraid, approvals, blacklists,
captcha, connections, disabling, filters, greetings, locks, notes, pins,
reactions, reports, rules, and warns. Import and reset are transactional: if one
selected module fails, no selected module is changed.

The automatic raid detection settings (`/autolockdown`: the join surge and flood
triggers and their thresholds) are not part of a backup. Export does not write
them, import does not restore them, and reset does not clear them. The AntiRaid
module of a backup still holds the old `antiraid_settings` (the retired raid
mode's timings and auto threshold). Those values no longer control anything, so
restoring an old backup does not change a group's raid detection. Check it with
`/autolockdown` after an import. Lockdown and Staff Group state are not backed up
either.

## Available Commands

| Command | Description | Disableable |
|---------|-------------|-------------|
| `/export` | Export all group settings to a JSON file | ✅ |
| `/import` | Reply to a backup file to restore settings | ✅ |
| `/reset` | Reset all settings to default | ❌ |

## Usage Examples

### Basic Usage

```
/export
/import
/reset
```

For detailed command usage, refer to the commands table above.

## Required Permissions

- `/export` — Requires an admin with **Change Group Info**, and the bot must be an admin.
  Rate limited: 1 per 5 minutes.
- `/import` — Requires **Group Creator** (`RequireUserOwner`).
  Rate limited: 1 per 10 minutes.
- `/reset` — Requires **Group Creator** (`RequireUserOwner`).
  Rate limited: 1 per hour.

## Confirmation Flow

Both `/import` and `/reset` require explicit confirmation before executing:

1. After parsing the backup file (or reset modules), the bot shows a message
   listing which modules will be affected. An import
   card also names the federation the group would join, how many users would be
   approved and whether anonymous admins would be allowed without the proof. A
   federation that does not exist is not joined.
2. An **inline keyboard** with Confirm/Cancel buttons is attached:
   - **Confirm** — Executes the operation immediately.
   - **Cancel** — Cleans up pending state and aborts.
3. Only the group creator can click either button; non-creators see an alert.

## Version Compatibility

The current backup format is `1.1`. Imports also accept legacy `1.0` files while
preserving notes settings and user warning rows that `1.0` did not export.
Unsupported versions are rejected before the confirmation step.
