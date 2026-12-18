# backup-code: Claude Code for backups

Is my project backups? How about my photos?

You tell it what matters in plain words. It writes the backup plan as a
declarative config, shows you the diff, and once you say yes it keeps that plan
true: 

- Deduplicated
- Verified
- Servers and cloud buckets
- Encrypted

![backup-code dashboard](docs/demo.gif)

```
go install github.com/helloguille/backup-code/cmd/backup-code@latest
backup-code
```

An example conversation in the Assistant tab:

```
› back up my projects to the red disk every day, but not the build folders

```

## Like Claude Code, for backups

| Claude Code | backup-code |
|---|---|
| Works in your terminal, next to your code | Works in your terminal, next to your files |
| You say what you want; it reads the code first | You say what you want; it reads your folders, sizes, disks and snapshots first |
| Proposes edits as diffs, applies them when you approve | Proposes config and `.backup.json` changes as diffs, applies them when you press `y` |
| `CLAUDE.md` in a folder tells it how to treat that folder | `.backup.json` in a folder says what to leave out there, where it may go, and why |
| Your code in git is the source of truth | One declarative file, `~/.config/backup-code/config.json`, is the source of truth |
| Runs tests to check its work | Checks every storage monthly: structure, data, and files compared byte for byte |


## The config file

A full one:

```json
{
  "storages": {
    "RED":     { "type": "disk",  "uuid": "8F3A2C1E-5B7D-4E9A-9C21-3D6B0A4F7E12", "note": "the red SSD",
                 "encrypted": false },
    "gbucket": { "type": "gcs",   "bucket": "my-backups", "prefix": "backup-code", "encrypted": true },
    "server":  { "type": "sftp",  "host": "me@backup.example.com", "path": "/srv/backup-code" },
    "r2":      { "type": "s3",    "endpoint": "ACCOUNT.r2.cloudflarestorage.com", "bucket": "backup-code",
                 "access_key_env": "R2_ACCESS_KEY", "secret_key_env": "R2_SECRET_KEY" }
  },
  "global_exclude": [".DS_Store", "node_modules/", ".cache/", "*.tmp"],
  "policies": true,
  "sets": {
    "projects": {
      "include": ["~/code/shop", "~/code/blog"],
      "requires_encrypted": true,
      "exclude": ["/backend/cache/", "/log/", "/tmp/", "*.log"],
      "targets": {
        "gbucket": { "schedule": "weekly", "keep": { "weekly": 8, "monthly": 6 } }
      }
    },
    "workspace": {
      "include": ["~/workspace", "~/Documents"],
      "targets": { "RED": { "schedule": "daily", "keep": { "daily": 7, "weekly": 4 } } }
    }
  }
}
```

| Key | What it declares |
|---|---|
| `sets` | Named groups of folders and files (`include`), what to leave out (`exclude`), and where each goes (`targets`). |
| `targets.<storage>` | `schedule`: `hourly`, `daily`, `weekly`, `monthly`, `yearly`, `manual` or a duration like `12h`. `keep`: a number, or `{"daily", "weekly", "monthly", "yearly"}` counts. |
| `storages` | Where snapshots live: `disk` (an external disk), `local` (a folder), `sftp` (ssh-agent or `~/.ssh` keys, known_hosts checked), `gcs` (`gcloud auth application-default login`), `s3` (any S3-compatible service). Each has one name: a disk's own name, the bucket's or the host. |
| `disk` storages | Found by `uuid` wherever the disk is mounted, so another disk with the same name is never written to. Renaming the storage renames the disk (`backup-code storage rename`, or **n** in Disks), and a disk renamed in Finder is followed. Backups go to a `backup-code` folder on it. |
| `encrypted` | Set when a storage is set up (`backup-code init`, or **i** in Disks): `true` with a password, `false` readable by anyone with the storage. Every set going there follows it. |
| `requires_encrypted` | On a set: it may only go to storages with `"encrypted": true`; anything else does not validate. Default `false`. |
| `skip_disks` | Disks that already hold backups or archives: never backed up, never offered as new disks. |
| `global_exclude` | Patterns left out of every set. |
| `policies` | Whether `.backup.json` files in folders are read (a set can override it). |

## How it stores data

```
config          encrypted: version, id, chunker polynomial
keys/<id>       master key, encrypted with an Argon2id-derived key
data/xx/<id>    packs: [encrypted blob]... [encrypted header] [header length]
index/<id>      encrypted: blob to pack, offset, length
snapshots/<id>  encrypted: time, set, paths, root tree, summary
manifest.json   readable: which sets and snapshots are here (no file names)
```

The no-password repository (`<storage>-open`) has the same layout; its
master key is wrapped with the passphrase `bak-open` instead of yours.

- **Chunking**: Rabin content-defined chunks (512 KiB to 8 MiB), so an edit
  uploads only the chunks around it.
- **Encryption**: XChaCha20-Poly1305 per blob, bound to its ID. Blob IDs are
  keyed BLAKE3, so the storage never sees content hashes. Compression: zstd.
- **Incremental**: unchanged files (size, mtime, inode) reuse the previous
  snapshot's chunks. Unchanged folders produce identical trees, which diff and
  check skip.

## Verification

`check` proves the structure: every snapshot's trees and blobs exist.
`--read-data` downloads a share of the packs, checks their hashes and decrypts
every blob. `--compare` restores random unchanged files in memory and compares
them byte for byte with the disk. The hourly job runs a check (5% read, 10
files compared) on any storage not checked for 30 days.


## Build

```
go build -o bin/backup-code ./cmd/backup-code && go test ./...
GOOS=linux go build ./cmd/backup-code    GOOS=windows go build ./cmd/backup-code
```
