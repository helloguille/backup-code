```
██████╗  █████╗  ██████╗██╗  ██╗██╗   ██╗██████╗        ██████╗ ██████╗ ██████╗ ███████╗
██╔══██╗██╔══██╗██╔════╝██║ ██╔╝██║   ██║██╔══██╗      ██╔════╝██╔═══██╗██╔══██╗██╔════╝
██████╔╝███████║██║     █████╔╝ ██║   ██║██████╔╝█████╗██║     ██║   ██║██║  ██║█████╗
██╔══██╗██╔══██║██║     ██╔═██╗ ██║   ██║██╔═══╝ ╚════╝██║     ██║   ██║██║  ██║██╔══╝
██████╔╝██║  ██║╚██████╗██║  ██╗╚██████╔╝██║           ╚██████╗╚██████╔╝██████╔╝███████╗
╚═════╝ ╚═╝  ╚═╝ ╚═════╝╚═╝  ╚═╝ ╚═════╝ ╚═╝            ╚═════╝ ╚═════╝ ╚═════╝ ╚══════╝
```

# backup-code: Claude Code for backups

> Is my project backups? How about my photos?

Describe what you want to backup. 

It writes the backup plan as a declarative config, shows you the diff, and once you say yes it keeps that plan true: 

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

## The config file

<table>
  <tr>
    <td width="50%"><img src="docs/config.gif" alt="The config growing, set by set, shown as a staged diff in agentdiff"></td>
    <td width="50%"><img src="docs/config.png" alt="The finished config as a diff in agentdiff"></td>
  </tr>
  <tr>
    <td align="center">as the plan is written</td>
    <td align="center">the result</td>
  </tr>
</table>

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
| `targets.<storage>` | `schedule`: `hourly`, `daily`, `weekly`, `monthly`, `yearly`, `manual` or a duration like `12h`. `keep`: a number (the last N), or `{"last", "hourly", "daily", "weekly", "monthly", "yearly"}` counts: each keeps the newest snapshot of its last N periods. The two newest snapshots are always kept, so a backup can be compared with the one before. |
| `storages` | Where snapshots live: `disk` (an external disk), `local` (a folder), `sftp` (ssh-agent or `~/.ssh` keys, known_hosts checked), `gcs` (`gcloud auth application-default login`), `s3` (any S3-compatible service). Each has one name: a disk's own name, the bucket's or the host. |
| `disk` storages | Found by `uuid` wherever the disk is mounted, so another disk with the same name is never written to. Renaming the storage renames the disk (`backup-code storage rename`, or **n** in Disks), and a disk renamed in Finder is followed. Backups go to a `backup-code` folder on it. |
| `encrypted` | Set when a storage is set up (`backup-code init`, or **i** in Disks): `true` with a password, `false` readable by anyone with the storage. Every set going there follows it. |
| `requires_encrypted` | On a set: it may only go to storages with `"encrypted": true`; anything else does not validate. Default `false`. |
| `skip_disks` | Disks that already hold backups or archives: never backed up, never offered as new disks. |
| `global_exclude` | Patterns left out of every set. |
| `policies` | Whether `.backup.json` files in folders are read (a set can override it). |

## Build

```
go build -o bin/backup-code ./cmd/backup-code && go test ./...
GOOS=linux go build ./cmd/backup-code    GOOS=windows go build ./cmd/backup-code
```

## License

MIT, see [LICENSE](LICENSE).
