//go:build !darwin && !windows

package volume

import "fmt"

// Rename is not done on Linux: changing a label needs root and a tool for
// each filesystem, so backup-code says what to run instead.
func Rename(mount, name string) error {
	return fmt.Errorf("backup-code cannot rename disks here: rename %s with your disk tool (e2label, exfatlabel, fatlabel as root), then backup-code follows it", mount)
}
