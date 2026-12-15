# bak

Encrypted, deduplicated backups of folder sets to many storages, with a
terminal dashboard and a built-in Claude assistant. The design follows
[restic](https://github.com/restic/restic): content-defined chunks, encrypted
pack files, an index, one tree blob per folder, and wrapped key files.

```
bak                       dashboard: status · snapshots · policies · assistant
bak volume                detect disks and register them (also: bak volume add red /Volumes/RED)
bak init ssd              create the repository on a storage (password → system keyring)
bak backup [set] [--to s] back up now          bak backup --due   what the schedule says
bak preview projects      what would be included / excluded, and why
bak snapshots ssd         list                   bak diff ssd --set projects
bak restore ssd latest --set projects --target ~/restore [--include path]
bak check ssd [--read-data 10] [--compare 20]  verify
bak forget ssd [-n]       apply keep rules, prune unused data
bak policy list|show|edit folder               per-folder .backup.json
bak schedule install      hourly `backup --due` (launchd / systemd timer / Task Scheduler)
bak ask "why is projects so big?"
```

## Config — `~/.config/bak/config.json`

`bak example` prints a full one. Sets list folders; each target storage has
its own schedule (`hourly`…`yearly`, `manual`, or `12h`) and retention
(`"keep": 8` or `{"daily":7,"weekly":4,"monthly":6}`).

Storages: `local` (a folder, or `"volume"` + a folder inside a registered disk), `sftp` (host, path; ssh-agent / ~/.ssh keys,
known_hosts checked), `gcs` (bucket; `gcloud auth application-default login`),
`s3` (endpoint, bucket; any S3-compatible service).

Volumes work like Docker's named volumes: `bak volume add` records a disk's
UUID and creates a storage with the same name on it (in the folder `bak`). bak finds the disk wherever
the system mounts it, never writes to a different disk with the same label, and
scheduled backups to an unplugged disk wait until it is connected
(`bak volume ls` shows which are).

Folder policies (`.backup.json`) are read in every folder by default.
`"policies": false` at the top of the config turns them off everywhere, and
a set can override it with its own `"policies"`.

Exclude patterns are gitignore-like: `name` matches at any depth, `name/` only
folders, `/a/b` or `a/b` is anchored at the include root, `~/x` is absolute,
`*` and `**` glob. Prefer anchored patterns (`/log/`): an unanchored `log/` also
matches library folders such as `vendor/psr/log`.

## `.backup.json`

Drop one in any folder; it applies there and below:

```json
{ "skip": false, "exclude": ["tiles/", "*.tmp"], "only_storages": ["ssd"],
  "skip_storages": ["gbucket"], "max_file_size": "500MB", "note": "rebuildable" }
```

## Repository format

```
config          encrypted: version, id, chunker polynomial
keys/<id>       master key, encrypted with an Argon2id-derived key
data/xx/<id>    packs: [encrypted blob]… [encrypted header] [header length]
index/<id>      encrypted: blob → pack, offset, length
snapshots/<id>  encrypted: time, set, paths, root tree, summary
```

- Chunking: Rabin content-defined chunks (`restic/chunker`, 512 KiB–8 MiB):
  an edit re-uploads only the chunks around it.
- Encryption: XChaCha20-Poly1305 per blob, bound to its ID; blob IDs are keyed
  BLAKE3, so storage never sees content hashes. Compression: zstd.
- Files are named by the BLAKE3 hash of their bytes and never rewritten.
- Unchanged files (size, mtime, inode) reuse the previous snapshot's chunks;
  unchanged folders produce identical tree blobs, which diff and check skip.

## Verification

`check` proves the structure (every snapshot's trees and blobs). `--read-data`
downloads a share of the packs, checks their hashes and decrypts every blob.
`--compare` restores random unchanged files in memory and compares them byte
for byte with the disk. The scheduler runs a check (5 % read, 10 files) on any
storage not checked for 30 days.

## Assistant

Uses Claude (`claude-opus-5-5`; change with `"assistant": {"model", "effort"}`).
Sign in once with `ant auth login`, or set `ANTHROPIC_API_KEY`. It reads
config, status, snapshots, diffs, previews, disk usage and policies; config and
policy changes are shown as diffs and need your `y`, as do jobs it queues.

## Limits

- One machine writes to a repository at a time (local lock only).
- Passwords live in the system keyring (macOS Keychain, Windows Credential
  Manager, Secret Service on Linux): keep a copy in your password manager.
- Extended attributes, ACLs and hard links are not preserved.

## Build

```
go build -o bin/bak ./cmd/bak && go test ./...
```

## Systems

bak runs on macOS, Linux and Windows (amd64 and arm64):
`GOOS=linux go build ./cmd/bak`, `GOOS=windows go build ./cmd/bak`.

- Disks: `diskutil` on macOS, `lsblk` on Linux (filesystem UUID), the volume
  GUID on Windows, which stays the same whatever drive letter the disk gets.
- Snapshots store paths with `/`; on Windows the drive is the first folder
  (`C:\Users\me` is `/C/Users/me`), so `--include` takes the normal path.
- Online-only cloud files are detected on macOS and Windows (they are skipped
  in size counts, not downloaded); Linux sync clients keep real files.
