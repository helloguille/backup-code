// Package ops holds the operations shared by the command line, the TUI and
// the assistant: open a storage, back up a set, forget and prune, verify,
// restore, diff and preview.
package ops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/helloguille/backup-code/internal/sched"

	"github.com/helloguille/backup-code/internal/archiver"
	"github.com/helloguille/backup-code/internal/backend"
	"github.com/helloguille/backup-code/internal/backend/gcs"
	"github.com/helloguille/backup-code/internal/backend/local"
	"github.com/helloguille/backup-code/internal/backend/s3"
	"github.com/helloguille/backup-code/internal/backend/sftp"
	"github.com/helloguille/backup-code/internal/bak"
	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/checker"
	"github.com/helloguille/backup-code/internal/filter"
	"github.com/helloguille/backup-code/internal/repository"
	"github.com/helloguille/backup-code/internal/volume"
)

// Logf receives progress lines.
type Logf func(format string, args ...any)

func (l Logf) log(format string, args ...any) {
	if l != nil {
		l(format, args...)
	}
}

// LocalPath resolves where a local storage lives right now. For a storage on
// a registered volume it finds the disk by UUID; volume.ErrNotConnected means
// the disk is not plugged in.
func LocalPath(c *cfg.Config, st *cfg.Storage) (string, error) {
	if st.Volume == "" {
		return cfg.ExpandHome(st.Path), nil
	}
	v := c.Volumes[st.Volume]
	if v == nil {
		return "", fmt.Errorf("disk %q is not registered", st.Volume)
	}
	in, ok := volume.Find(v.UUID)
	if !ok {
		return "", fmt.Errorf("disk %s %w", v.Label, volume.ErrNotConnected)
	}
	if !in.Writable {
		return "", fmt.Errorf("disk %s is mounted read-only at %s", v.Label, in.Mount)
	}
	p := st.Path
	if p == "" {
		p = cfg.Name
	}
	return filepath.Join(in.Mount, p), nil
}

// Available reports whether a storage can be reached without connecting to it.
// Only disks are checked; network storages are assumed reachable.
func Available(c *cfg.Config, name string) (bool, string) {
	st, ok := c.Storages[name]
	if !ok {
		return false, "unknown storage"
	}
	offline := func(why string) (bool, string) { return false, "OFFLINE storage " + name + " (" + why + ")" }
	if st.Type == "local" && st.Volume != "" {
		if _, err := LocalPath(c, st); err != nil {
			if v := c.Volumes[st.Volume]; v != nil && v.Label == name {
				return offline("its disk is " + volume.ErrNotConnected.Error()) // one name: no need to say it twice
			}
			return offline(err.Error())
		}
	}
	if st.Type == "local" && st.Volume == "" {
		// backup-code init creates the folder itself, but not the disk it is on
		parent := filepath.Dir(cfg.ExpandHome(st.Path))
		if _, err := os.Stat(parent); err != nil {
			return offline(parent + " not found: a wrong path, or its disk is " + volume.ErrNotConnected.Error())
		}
	}
	return true, ""
}

// OpenBackend connects to a storage.
func OpenBackend(ctx context.Context, c *cfg.Config, name string, st *cfg.Storage, create bool) (backend.Backend, error) {
	switch st.Type {
	case "local":
		dir, err := LocalPath(c, st)
		if err != nil {
			return nil, err
		}
		return local.Open(dir, create || st.Volume != "")
	case "sftp":
		return sftp.Open(st.Host, st.Path, st.Identity, create)
	case "gcs":
		return gcs.Open(ctx, st.Bucket, st.Prefix)
	case "s3":
		return s3.Open(ctx, s3.Options{Endpoint: st.Endpoint, Bucket: st.Bucket, Prefix: st.Prefix, Region: st.Region,
			Profile: st.Profile, AccessKeyEnv: st.AccessKeyEnv, SecretKeyEnv: st.SecretKeyEnv, Insecure: st.Insecure}, create)
	}
	return nil, fmt.Errorf("storage %q: unknown type %q", name, st.Type)
}

func storage(c *cfg.Config, name string) (*cfg.Storage, error) {
	st, ok := c.Storages[name]
	if !ok {
		return nil, fmt.Errorf("no storage called %q (have: %s)", name, strings.Join(c.StorageNames(), ", "))
	}
	return st, nil
}

func parallel(st *cfg.Storage) int {
	if st.Parallel > 0 {
		return st.Parallel
	}
	if st.Type == "local" {
		return 4
	}
	return 8
}

// Init creates the repository on a storage. The caller stores the password.
func Init(ctx context.Context, c *cfg.Config, name, password string) (string, error) {
	st, err := storage(c, name)
	if err != nil {
		return "", err
	}
	be, err := OpenBackend(ctx, c, name, st, true)
	if err != nil {
		return "", err
	}
	defer be.Close()
	if _, err := repository.Init(ctx, be, password); err != nil {
		return "", err
	}
	return be.Location(), nil
}

// Open unlocks a storage's repository and loads its index.
func Open(ctx context.Context, c *cfg.Config, name string) (*repository.Repository, error) {
	st, err := storage(c, name)
	if err != nil {
		return nil, err
	}
	pw, err := cfg.Password(name)
	if err != nil {
		return nil, err
	}
	be, err := OpenBackend(ctx, c, name, st, false)
	if err != nil {
		return nil, err
	}
	repo, err := repository.Open(ctx, be, pw, parallel(st))
	if err != nil {
		be.Close()
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if err := repo.LoadIndex(ctx); err != nil {
		repo.Close()
		return nil, err
	}
	return repo, nil
}

// Includes resolves a set's include paths to clean absolute paths.
func Includes(set *cfg.Set) []string {
	var out []string
	for _, p := range set.Include {
		p = cfg.ExpandHome(p)
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		out = append(out, filepath.Clean(p))
	}
	return out
}

// Rules builds the starting exclude rules of a set.
func Rules(c *cfg.Config, set *cfg.Set) (*filter.Rules, error) {
	r, err := filter.NewLists(Includes(set),
		filter.List{Origin: "global", Patterns: c.GlobalExclude},
		filter.List{Origin: "set", Patterns: set.Exclude})
	if err != nil || c.ReadPolicies(set) {
		return r, err
	}
	return r.WithoutPolicies(), nil
}

// BackupResult reports one finished backup.
type BackupResult struct {
	Snapshot *bak.Snapshot
	Forgot   int
	Prune    *repository.PruneStats
}

// Backup runs one set to one storage, applies retention and records state.
func Backup(ctx context.Context, c *cfg.Config, setName, stName string, prog *archiver.Progress, logf Logf) (res *BackupResult, err error) {
	set, ok := c.Sets[setName]
	if !ok {
		return nil, fmt.Errorf("no set called %q", setName)
	}
	target, ok := set.Targets[stName]
	if !ok {
		return nil, fmt.Errorf("set %q has no target %q", setName, stName)
	}
	key := cfg.Pair{Set: setName, Storage: stName}.Key()
	start := time.Now()
	_ = cfg.UpdateState(func(s *cfg.State) { s.Run(key).LastStart = start })
	defer func() {
		_ = cfg.UpdateState(func(s *cfg.State) {
			r := s.Run(key)
			if err != nil {
				r.LastError, r.LastErrorAt = err.Error(), time.Now()
				return
			}
			sum := res.Snapshot.Summary
			r.LastSuccess, r.LastError = time.Now(), ""
			r.LastSnapshot = res.Snapshot.ID().Str()
			r.Files, r.Bytes, r.NewBytes = sum.TotalFiles, sum.TotalBytes, sum.BytesAdded
			r.Warnings = len(sum.Warnings)
			r.Duration = time.Since(start).Round(time.Second).String()
			r.Open = set.Open()
		})
	}()

	unlock, err := cfg.LockStorage(stName)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if state, _ := cfg.LoadState(); state != nil && NeedsMigration(c, setName, state.Runs[key]) {
		return nil, fmt.Errorf("%s changed to %s: its snapshots on %s are still %s. Run `backup-code migrate %s %s` (or press M) first",
			setName, kindWord(set.Open()), stName, kindWord(!set.Open()), setName, stName)
	}
	logf.log("opening %s", stName)
	repo, err := OpenFor(ctx, c, stName, set.Open(), true)
	if err != nil {
		return nil, err
	}
	defer repo.Close()

	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return nil, err
	}
	var parent *bak.Snapshot
	if prev := snaps.OfSet(setName); len(prev) > 0 {
		parent = prev[0]
		logf.log("parent snapshot %s from %s", parent.ID().Str(), parent.Time.Local().Format("2006-01-02 15:04"))
	}
	rules, err := Rules(c, set)
	if err != nil {
		return nil, err
	}
	paths := Includes(set)
	logf.log("backing up %s → %s", setName, stName)
	arch := archiver.New(repo, archiver.Options{Storage: stName, Rules: rules, Parent: parent, Progress: prog})
	tree, sum, err := arch.Snapshot(ctx, paths)
	if err != nil {
		return nil, err
	}
	host, _ := os.Hostname()
	sn := &bak.Snapshot{Time: time.Now(), Tree: tree, Set: setName, Paths: paths, Hostname: host, Summary: sum}
	if u, err := user.Current(); err == nil {
		sn.Username = u.Username
	}
	if parent != nil {
		id := parent.ID()
		sn.Parent = &id
	}
	if err := repo.SaveSnapshot(ctx, sn); err != nil {
		return nil, err
	}
	res = &BackupResult{Snapshot: sn}
	logf.log("snapshot %s saved: %d files, %s added", sn.ID().Str(), sum.TotalFiles, HumanBytes(sum.BytesAdded))

	if !target.Keep.IsZero() {
		snaps = append(snaps, sn)
		removed, err := forget(ctx, repo, snaps.OfSet(setName), target.Keep)
		if err != nil {
			return res, err
		}
		res.Forgot = removed
		if removed > 0 {
			logf.log("forgot %d old snapshots (%s); pruning", removed, target.Keep)
			st, err := prune(ctx, repo, logf)
			if err != nil {
				return res, err
			}
			res.Prune = &st
		}
	}
	if err := WriteManifest(ctx, c, stName, repo); err != nil {
		logf.log("warning: manifest not written: %v", err)
	} else if c.WriteManifest(stName) {
		logf.log("manifest updated: %s", ManifestJSON)
	}
	if set.Open() {
		if dir, err := UpdateLatest(ctx, c, stName, repo, sn); err != nil {
			logf.log("warning: readable copy not updated: %v", err)
		} else if dir != "" {
			logf.log("readable copy updated: %s", dir)
		}
	}
	return res, nil
}

// ExpirePolicy converts the config's retention.
func ExpirePolicy(r cfg.Retention) bak.ExpirePolicy {
	return bak.ExpirePolicy{Last: r.Last, Hourly: r.Hourly, Daily: r.Daily, Weekly: r.Weekly, Monthly: r.Monthly, Yearly: r.Yearly}
}

func forget(ctx context.Context, repo *repository.Repository, snaps bak.Snapshots, keep cfg.Retention) (int, error) {
	_, remove := bak.ApplyPolicy(snaps, ExpirePolicy(keep))
	for _, sn := range remove {
		if err := repo.RemoveSnapshot(ctx, sn.ID()); err != nil {
			return 0, err
		}
	}
	return len(remove), nil
}

func prune(ctx context.Context, repo *repository.Repository, logf Logf) (repository.PruneStats, error) {
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return repository.PruneStats{}, err
	}
	used, err := repo.UsedBlobs(ctx, snaps)
	if err != nil {
		return repository.PruneStats{}, err
	}
	return repo.Prune(ctx, used, func(s string) { logf.log("%s", s) })
}

// ForgetAndPrune applies every target's retention on a storage, then prunes,
// in each of its repositories.
func ForgetAndPrune(ctx context.Context, c *cfg.Config, stName string, dryRun bool, logf Logf) error {
	unlock, err := cfg.LockStorage(stName)
	if err != nil {
		return err
	}
	defer unlock()
	repos, err := Repos(ctx, c, stName)
	if err != nil {
		return err
	}
	defer func() {
		for _, r := range repos {
			r.Close()
		}
	}()
	for _, r := range repos {
		if len(repos) > 1 {
			logf.log("%s repository", kindWord(r.Open))
		}
		if err := forgetAndPrune(ctx, c, stName, r.Repository, dryRun, logf); err != nil {
			return err
		}
	}
	return nil
}

func forgetAndPrune(ctx context.Context, c *cfg.Config, stName string, repo *repository.Repository, dryRun bool, logf Logf) error {
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		return err
	}
	for _, setName := range c.SetNames() {
		t := c.Sets[setName].Targets[stName]
		if t == nil || t.Keep.IsZero() || len(snaps.OfSet(setName)) == 0 {
			continue
		}
		keep, remove := bak.ApplyPolicy(snaps.OfSet(setName), ExpirePolicy(t.Keep))
		logf.log("%s: keep %d, remove %d (%s)", setName, len(keep), len(remove), t.Keep)
		if dryRun {
			for _, sn := range remove {
				logf.log("  would remove %s %s", sn.ID().Str(), sn.Time.Local().Format("2006-01-02 15:04"))
			}
			continue
		}
		if _, err := forget(ctx, repo, snaps.OfSet(setName), t.Keep); err != nil {
			return err
		}
	}
	if dryRun {
		return nil
	}
	st, err := prune(ctx, repo, logf)
	if err != nil {
		return err
	}
	logf.log("prune: %d packs deleted, %d repacked, %s freed", st.PacksDeleted, st.PacksRepacked, HumanBytes(st.BytesFreed))
	if err := WriteManifest(ctx, c, stName, repo); err != nil {
		logf.log("warning: manifest not written: %v", err)
	}
	return nil
}

// Verify checks a storage's repositories and records the outcome.
func Verify(ctx context.Context, c *cfg.Config, stName string, opt checker.Options) (*checker.Result, error) {
	repos, err := Repos(ctx, c, stName)
	if err != nil {
		return nil, err
	}
	defer func() {
		for _, r := range repos {
			r.Close()
		}
	}()
	var all *checker.Result
	for _, r := range repos {
		res, err := checker.Check(ctx, r.Repository, opt)
		if err != nil {
			return res, err
		}
		if all == nil {
			all = res
		} else {
			all.Merge(res)
		}
	}
	if all == nil {
		return nil, fmt.Errorf("%s holds no repository yet", stName)
	}
	_ = cfg.UpdateState(func(s *cfg.State) {
		s.Verify[stName] = &cfg.VerifyState{At: time.Now(), OK: all.OK(), Summary: all.Summary()}
	})
	return all, nil
}

// Due lists the pairs whose schedule says they should run now.
func Due(c *cfg.Config, st *cfg.State, now time.Time) []cfg.Pair {
	var out []cfg.Pair
	for _, p := range c.Pairs() {
		sch, _ := cfg.ParseSchedule(p.Target.Schedule)
		if sch.Manual() {
			continue
		}
		var last time.Time
		if r := st.Runs[p.Key()]; r != nil {
			last = r.LastSuccess
		}
		if !now.Before(sch.Next(last)) {
			out = append(out, p)
		}
	}
	return out
}

// VerifyDue lists storages not verified for a month (that have backups).
func VerifyDue(c *cfg.Config, st *cfg.State, now time.Time) []string {
	var out []string
	for _, name := range c.StorageNames() {
		used := false
		for _, p := range c.Pairs() {
			if p.Storage == name && st.Runs[p.Key()] != nil && !st.Runs[p.Key()].LastSuccess.IsZero() {
				used = true
			}
		}
		v := st.Verify[name]
		if used && (v == nil || now.Sub(v.At) > 30*24*time.Hour) {
			out = append(out, name)
		}
	}
	return out
}

// RunDue runs every due backup, then monthly verification. One failure does
// not stop the others; all errors are returned together.
func RunDue(ctx context.Context, c *cfg.Config, logf Logf) error {
	st, err := cfg.LoadState()
	if err != nil {
		return err
	}
	var errs []error
	sched.Beat() // the dashboard and the assistant tell from this that the hourly job runs
	due := Due(c, st, time.Now())
	if len(due) == 0 {
		logf.log("nothing due")
	}
	for _, p := range due {
		if NeedsMigration(c, p.Set, st.Runs[p.Key()]) {
			logf.log("%s → %s: now %s, waiting for backup-code migrate %s %s (or M in the dashboard)", p.Set, p.Storage, kindWord(c.Sets[p.Set].Open()), p.Set, p.Storage)
			continue
		}
		if ok, why := Available(c, p.Storage); !ok {
			logf.log("%s → %s: %s, will run when it is connected", p.Set, p.Storage, why)
			continue
		}
		if _, err := Backup(ctx, c, p.Set, p.Storage, nil, logf); err != nil {
			logf.log("%s → %s failed: %v", p.Set, p.Storage, err)
			errs = append(errs, fmt.Errorf("%s → %s: %w", p.Set, p.Storage, err))
		}
	}
	st, _ = cfg.LoadState()
	for _, name := range VerifyDue(c, st, time.Now()) {
		if ok, _ := Available(c, name); !ok {
			continue
		}
		logf.log("monthly check of %s", name)
		res, err := Verify(ctx, c, name, checker.Options{ReadDataPercent: 5, CompareFiles: 10})
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("check %s: %w", name, err))
		case !res.OK():
			errs = append(errs, fmt.Errorf("check %s: %s", name, res.Summary()))
		default:
			logf.log("%s", res.Summary())
		}
	}
	return errors.Join(errs...)
}

// FindSnapshot resolves "latest", "latest~N" (within set) or an ID prefix.
func FindSnapshot(snaps bak.Snapshots, set, ref string) (*bak.Snapshot, error) {
	list := snaps
	if set != "" {
		list = snaps.OfSet(set)
	}
	if ref == "" || ref == "latest" || strings.HasPrefix(ref, "latest~") {
		n := 0
		if s, ok := strings.CutPrefix(ref, "latest~"); ok {
			var err error
			if n, err = strconv.Atoi(s); err != nil {
				return nil, fmt.Errorf("bad snapshot reference %q", ref)
			}
		}
		if n >= len(list) {
			return nil, fmt.Errorf("no snapshot %s for set %q", ref, set)
		}
		return list[n], nil
	}
	var found *bak.Snapshot
	for _, sn := range snaps {
		if strings.HasPrefix(sn.ID().String(), ref) {
			if found != nil {
				return nil, fmt.Errorf("snapshot prefix %q is ambiguous", ref)
			}
			found = sn
		}
	}
	if found == nil {
		return nil, fmt.Errorf("no snapshot %q", ref)
	}
	return found, nil
}

// Preview shows what a backup of set to storage would include.
func Preview(ctx context.Context, c *cfg.Config, setName, stName string) (*archiver.ScanResult, error) {
	set, ok := c.Sets[setName]
	if !ok {
		return nil, fmt.Errorf("no set called %q", setName)
	}
	rules, err := Rules(c, set)
	if err != nil {
		return nil, err
	}
	return archiver.Scan(ctx, Includes(set), rules, stName), nil
}

// HumanBytes formats a byte count.
func HumanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
