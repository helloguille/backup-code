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

![The config file, in a terminal](docs/config.png)

<details>
<summary>As text</summary>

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

</details>

## Build

```
go build -o bin/backup-code ./cmd/backup-code && go test ./...
GOOS=linux go build ./cmd/backup-code    GOOS=windows go build ./cmd/backup-code
```

## License

MIT, see [LICENSE](LICENSE).
