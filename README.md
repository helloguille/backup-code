<p align="center">
  <img src="docs/logo.png" alt="backup-code" width="720">
</p>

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

> back up my projects to my SSD_Blue disk every day, but exclude the build and logs folders

## Declarative backups

You don't write backup scripts or schedule commands. You declare what should be true ("my projects are on SSD_Blue, daily, without build folders") and backup-code works out the steps to get there and stay there.

- **The config is the plan.** One file says what is backed up, where, and how often.
- **Changes are diffs.** Every edit, yours or the assistant's, is shown as a diff before it applies.
- **The plan is kept true.** backup-code compares the config with reality and fixes the difference.

## The config file

<img src="docs/config.png" alt="The config file, in a terminal" width="560">

## Build

```
go build -o bin/backup-code ./cmd/backup-code && go test ./...
GOOS=linux go build ./cmd/backup-code    GOOS=windows go build ./cmd/backup-code
```

## License

MIT, see [LICENSE](LICENSE).
