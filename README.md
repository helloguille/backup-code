# backup-code: Claude Code for backups

You tell it what matters in plain words. It writes the backup plan as a
declarative config, shows you the diff, and once you say yes it keeps that plan
true: deduplicated, verified snapshots on your disks, servers and cloud
buckets, encrypted or, set by set, readable without backup-code.

![backup-code dashboard](docs/demo.gif)

```
go install github.com/helloguille/backup-code/cmd/backup-code@latest
backup-code
```

An example conversation in the Assistant tab:

```
› back up my projects to the red disk every day, but not the build folders

  ~/code holds 41 projects (5.8 GiB to back up). Build output is already
  left out by the global excludes (node_modules/, target/, tmp/), except
  ~/code/blog/backend/cache/, which is 8.3 GiB of generated files.
  I'll add a set "projects" for ~/code, going to RED daily, keeping 7 daily
  and 4 weekly, and exclude /blog/backend/cache/.

  ~/.config/backup-code/config.json
  +   "projects": {
  +     "include": ["~/code"],
  +     "exclude": ["/blog/backend/cache/"],
  +     "targets": { "RED": { "schedule": "daily", "keep": { "daily": 7, "weekly": 4 } } }
  +   }

  apply this change? y/n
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

The assistant never sees passwords or encryption keys, and nothing changes
without your approval. You can always skip it: edit the config by hand
(`backup-code config` opens it in `$EDITOR` and validates it), or keep it in git with
your dotfiles.

## How it works

1. **Declare** the end state: which folders form a set, where each set goes,
   how often, and how many snapshots to keep.
2. **backup-code keeps it true**: an hourly job runs whatever is due, waits for
   unplugged disks, and checks each storage monthly. The footer of the
   dashboard says whether it is running.
3. **Look and ask**: the dashboard shows every set, what it includes and
   leaves out, the next and last backup, and a log of everything backup-code did. Ask
   the assistant anything about it, from "why is projects so big?" to "when
   does my photo library run next?"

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

### Encrypted or not, per storage

Each storage is encrypted or not, chosen once when you set it up:

```
$ backup-code init RED
Set up storage RED
  1. Encrypted (with password)
  2. Not encrypted (no password)
```

or **i** in the Disks tab. The choice is kept in the config as the storage's
`"encrypted"`, and every set going there follows it. A set that must never be
readable without a password says `"requires_encrypted": true`: pointing it at
an unencrypted storage is a config error, and setting up a storage it uses
offers only the password.

Both kinds are the same repository format with the same features
(snapshots, history, keep rules, restore, diff, checks). Only the key
differs: an unencrypted storage keeps its repository next to where the
encrypted one would be, with a key that opens with the published passphrase
`bak-open`, so it opens with backup-code alone. On an unencrypted disk or local
folder, backup-code also keeps the latest snapshot of each set as plain files you
can open in Finder or Explorer, without backup-code:

```
/Volumes/RED/backup-code/               encrypted
/Volumes/RED/backup-code-open/          not encrypted
/Volumes/RED/backup-code-latest/photos/ the latest backup of photos, as plain files
```

Older versions are read through backup-code (Snapshots tab, `backup-code restore`).
Whoever has the disk, or the cloud provider, can read an unencrypted storage.

Setting a storage up again the other way leaves the snapshots in the other
repository, and backups there wait until you migrate them: `backup-code migrate
photos`, or **M** in Overview. It copies every snapshot with its date, checks
each copy, then asks before removing the old ones. Run it again after an
interruption: what was copied is skipped.

### Rules next to the files: `.backup.json`

A folder can declare its own rules, which apply there and below. Think of it as
`.gitignore` for backups, with a little more:

```json
{ "skip": false, "exclude": ["tiles/", "*.tmp"], "only_storages": ["RED"],
  "skip_storages": ["gbucket"], "max_file_size": "500MB", "note": "rebuildable" }
```

## The dashboard

`backup-code` opens six tabs:

- **Overview**: every set, its label (OK, due, failing), what it includes and
  leaves out with sizes, the next backup, the last backup and the last check.
  Enter opens any path to see why it is included or excluded; `p` edits the rule.
- **Plan**: the config file in an editor. `ctrl+s` checks it as backup-code reads
  it (with the line of any mistake) and saves it; `ctrl+r` drops your changes.
- **Snapshots**: snapshots by date. Browse the files of any snapshot, see what
  changed, and restore a file or folder to where it came from (current versions
  are kept, renamed) or to a new folder.
- **Disks**: connected and registered disks, what each one backs up, and when
  it last did.
- **Log**: everything backup-code did on this computer, from the hourly job, commands
  and the dashboard, by day. It is the file `backup-code.log` in backup-code's state folder,
  the same on every system.
- **Assistant**: chat with Claude about your backups. It always names the full
  path of what it talks about, and every change waits for your approval.

The footer shows whether automatic backups are running.

## Commands

```
backup-code                                            the dashboard
backup-code disk                                       register and eject disks (Disks tab)
backup-code init RED                                   set a storage up: encrypted (password to the keyring) or not; i in Disks
backup-code backup [set] [--to RED]                    back up now
backup-code backup --due                               whatever the schedule says is due
backup-code preview projects                           what is included and left out, and why
backup-code snapshots RED                              list snapshots
backup-code diff                                       what changed between two snapshots
backup-code restore RED latest --set projects --target ~/restore
backup-code check RED [--read-data 10] [--compare 20]  verify
backup-code forget RED [-n]                            apply keep rules, prune unused data
backup-code migrate photos                             move a set's snapshots after its storage's encryption changed
backup-code storage rename A B                         rename a storage and its disk
backup-code policy list|show|edit DIR                  per-folder .backup.json
backup-code schedule install                           hourly job: launchd, systemd timer or Task Scheduler
backup-code manifest                                   rewrite the readable manifest.json on storages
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

## Formerly bak

The first run moves what still has the old name (config, state, the hourly
job, keyring entries, and the folders on each disk once it is plugged in).
`$BAK_*` variables still work, and repositories are unchanged. A config with
the old `volumes` list is saved again with disk storages and `skip_disks`.

## Build

```
go build -o bin/backup-code ./cmd/backup-code && go test ./...
GOOS=linux go build ./cmd/backup-code    GOOS=windows go build ./cmd/backup-code
```
