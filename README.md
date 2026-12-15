# bak: Claude Code for backups

You tell it what matters in plain words. It writes the backup plan as a
declarative config, shows you the diff, and once you say yes it keeps that plan
true: encrypted, deduplicated, verified snapshots on your disks, servers and
cloud buckets.

```
bak                       dashboard: Overview | Snapshots | Disks | Log | Assistant
```

An example conversation in the Assistant tab:

```
› back up my projects to the red disk every day, but not the build folders

  ~/webapps holds 41 projects (5.8 GiB to back up). Build output is already
  left out by the global excludes (node_modules/, target/, tmp/), except
  ~/webapps/airlineceo/backend/cache/, which is 8.3 GiB of generated files.
  I'll add a set "projects" for ~/webapps, going to red daily, keeping 7 daily
  and 4 weekly, and exclude /airlineceo/backend/cache/.

  ~/.config/bak/config.json
  +   "projects": {
  +     "include": ["~/webapps"],
  +     "exclude": ["/airlineceo/backend/cache/"],
  +     "targets": { "red": { "schedule": "daily", "keep": { "daily": 7, "weekly": 4 } } }
  +   }

  apply this change? y/n
```

## Like Claude Code, for backups

| Claude Code | bak |
|---|---|
| Works in your terminal, next to your code | Works in your terminal, next to your files |
| You say what you want; it reads the code first | You say what you want; it reads your folders, sizes, disks and snapshots first |
| Proposes edits as diffs, applies them when you approve | Proposes config and `.backup.json` changes as diffs, applies them when you press `y` |
| `CLAUDE.md` in a folder tells it how to treat that folder | `.backup.json` in a folder says what to leave out there, where it may go, and why |
| Your code in git is the source of truth | One declarative file, `~/.config/bak/config.json`, is the source of truth |
| Runs tests to check its work | Checks every storage monthly: structure, data, and files compared byte for byte |

The assistant never sees passwords or encryption keys, and nothing changes
without your approval. You can always skip it: edit the config by hand
(`bak config` opens it in `$EDITOR` and validates it), or keep it in git with
your dotfiles.

## How it works

1. **Declare** the end state: which folders form a set, where each set goes,
   how often, and how many snapshots to keep.
2. **bak keeps it true**: an hourly job runs whatever is due, waits for
   unplugged disks, and checks each storage monthly. The footer of the
   dashboard says whether it is running.
3. **Look and ask**: the dashboard shows every set, what it includes and
   leaves out, the next and last backup, and a log of everything bak did. Ask
   the assistant anything about it, from "why is projects so big?" to "when
   does my photo library run next?"

## The config file

A full one:

```json
{
  "volumes": {
    "red": { "uuid": "51D49780-017D-4EBC-AB81-6002D8F6DAC0", "label": "RED" }
  },
  "storages": {
    "ssd":     { "type": "local", "volume": "red", "path": "bak" },
    "gbucket": { "type": "gcs",   "bucket": "my-backups", "prefix": "bak" },
    "server":  { "type": "sftp",  "host": "me@backup.example.com", "path": "/srv/bak" },
    "r2":      { "type": "s3",    "endpoint": "ACCOUNT.r2.cloudflarestorage.com", "bucket": "bak",
                 "access_key_env": "R2_ACCESS_KEY", "secret_key_env": "R2_SECRET_KEY" }
  },
  "global_exclude": [".DS_Store", "node_modules/", ".cache/", "*.tmp"],
  "policies": true,
  "sets": {
    "projects": {
      "include": ["~/webapps/pms", "~/webapps/airlineceo"],
      "exclude": ["/backend/cache/", "/log/", "/tmp/", "*.log"],
      "targets": {
        "ssd":     { "schedule": "weekly", "keep": { "weekly": 8, "monthly": 6 } },
        "gbucket": { "schedule": "yearly", "keep": 3 }
      }
    },
    "workspace": {
      "include": ["~/workspace", "~/Documents"],
      "targets": { "ssd": { "schedule": "daily", "keep": { "daily": 7, "weekly": 4 } } }
    }
  }
}
```

| Key | What it declares |
|---|---|
| `sets` | Named groups of folders and files (`include`), what to leave out (`exclude`), and where each goes (`targets`). |
| `targets.<storage>` | `schedule`: `hourly`, `daily`, `weekly`, `monthly`, `yearly`, `manual` or a duration like `12h`. `keep`: a number, or `{"daily", "weekly", "monthly", "yearly"}` counts. |
| `storages` | Where snapshots live: `local` (a folder, or a folder on a registered `volume`), `sftp` (ssh-agent or `~/.ssh` keys, known_hosts checked), `gcs` (`gcloud auth application-default login`), `s3` (any S3-compatible service). |
| `volumes` | Disks registered by UUID, like Docker named volumes: bak finds the disk wherever it is mounted and never writes to a different disk with the same label. |
| `global_exclude` | Patterns left out of every set. |
| `policies` | Whether `.backup.json` files in folders are read (a set can override it). |

Exclude patterns follow [`.gitignore`](https://git-scm.com/docs/gitignore)
exactly, with the include root (or the folder of a `.backup.json`) as the
repository root:

| Pattern | Matches |
|---|---|
| `name` | any file or folder called `name`, at any depth |
| `name/` | only folders called `name` |
| `*.log`, `?`, `[a-z]`, `[!a-z]` | globs; `*` and `?` never match `/` |
| `**/x`, `a/**`, `a/**/b` | any number of folders |
| `/a/b`, `a/b` | a slash at the start or in the middle anchors the pattern |
| `!pattern` | includes again what an earlier pattern left out; the last match wins |
| `# text` | a comment (`\#` and `\!` for names starting with them) |

As in git, nothing inside a left-out folder can be included again: use
`logs/*` with `!logs/keep.txt`, not `logs/` with it. One addition: `~/x` is an
absolute path in your home folder. Prefer anchored patterns (`/log/`): a plain
`log/` also matches library folders such as `vendor/psr/log`.

### Rules next to the files: `.backup.json`

A folder can declare its own rules, which apply there and below. Think of it as
`.gitignore` for backups, with a little more:

```json
{ "skip": false, "exclude": ["tiles/", "*.tmp"], "only_storages": ["ssd"],
  "skip_storages": ["gbucket"], "max_file_size": "500MB", "note": "rebuildable" }
```

## The dashboard

`bak` opens five tabs:

- **Overview**: every set, its label (OK, due, failing), what it includes and
  leaves out with sizes, the next backup, the last backup and the last check.
  Enter opens any path to see why it is included or excluded; `p` edits the rule.
- **Snapshots**: snapshots by date. Browse the files of any snapshot, see what
  changed, and restore a file or folder to where it came from (current versions
  are kept, renamed) or to a new folder.
- **Disks**: connected and registered disks, what each one backs up, and when
  it last did.
- **Log**: everything bak did on this computer, from the hourly job, commands
  and the dashboard, by day. It is the file `bak.log` in bak's state folder,
  the same on every system.
- **Assistant**: chat with Claude about your backups. It always names the full
  path of what it talks about, and every change waits for your approval.

The footer shows whether automatic backups are running.

## Commands

```
bak volume                detect disks and register them (also: bak volume add red /Volumes/RED)
bak init ssd              create the encrypted repository on a storage (password goes to the system keyring)
bak backup [set] [--to s] back up now               bak backup --due    what the schedule says
bak preview projects      what would be included and left out, and why, without reading files
bak snapshots ssd         list snapshots
bak diff                  what changed between two snapshots (asks for storage, set, from and to)
bak ls ssd latest --set projects
bak restore ssd latest --set projects --target ~/restore [--include path]
bak check ssd [--read-data 10] [--compare 20]      verify
bak forget ssd [-n]       apply keep rules, prune unused data
bak policy list|show|edit folder                    per-folder .backup.json
bak schedule install      hourly backup --due (launchd, systemd timer or Task Scheduler)
bak manifest              rewrite the readable manifest.json on storages
```

## Assistant

Uses Claude (`claude-opus-5-5` by default; change it with
`"assistant": {"model": "...", "effort": "..."}`). Sign in once with
`ant auth login`, or set `ANTHROPIC_API_KEY`.

It can read the config, status, snapshots, diffs, previews, disk usage and
folder rules. It cannot see passwords or encryption keys. Config and rule
changes are shown as diffs, and backups it queues are listed, and nothing
happens until you press `y`.

## How it stores data

The design follows [restic](https://github.com/restic/restic):

```
config          encrypted: version, id, chunker polynomial
keys/<id>       master key, encrypted with an Argon2id-derived key
data/xx/<id>    packs: [encrypted blob]... [encrypted header] [header length]
index/<id>      encrypted: blob to pack, offset, length
snapshots/<id>  encrypted: time, set, paths, root tree, summary
manifest.json   readable: which sets and snapshots are here (no file names)
```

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

## Systems

macOS, Linux and Windows (amd64 and arm64).

- **Disks**: `diskutil` on macOS, `lsblk` on Linux (filesystem UUID), the volume
  GUID on Windows, which stays the same whatever drive letter the disk gets.
- **Paths**: snapshots store paths with `/`. On Windows the drive is the first
  folder (`C:\Users\me` is `/C/Users/me`), and `--include` takes the normal path.
- **Cloud files**: online-only files are detected on macOS and Windows and
  skipped in size counts, not downloaded.

## Limits

- One machine writes to a repository at a time (local lock only).
- Passwords live in the system keyring (macOS Keychain, Windows Credential
  Manager, Secret Service on Linux). Keep a copy in your password manager:
  without it the backups cannot be read.
- Extended attributes, ACLs and hard links are not preserved.

## Build

```
go build -o bin/bak ./cmd/bak && go test ./...
GOOS=linux go build ./cmd/bak    GOOS=windows go build ./cmd/bak
```
