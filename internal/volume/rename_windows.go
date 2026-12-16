package volume

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

// Rename changes the label of the drive mounted at mount (E:\).
func Rename(mount, name string) error {
	drive := strings.TrimRight(filepath.VolumeName(mount), `\`)
	out, err := exec.Command("cmd", "/c", "label", drive, name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the disk could not be renamed (it may need an administrator): %s", strings.TrimSpace(string(out)))
	}
	Forget()
	return nil
}
