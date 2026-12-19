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

## The config file

![The config file, in a terminal](docs/config.png)

## Build

```
go build -o bin/backup-code ./cmd/backup-code && go test ./...
GOOS=linux go build ./cmd/backup-code    GOOS=windows go build ./cmd/backup-code
```

## License

MIT, see [LICENSE](LICENSE).
