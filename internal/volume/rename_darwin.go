package volume

import (
	"fmt"
	"os/exec"
	"strings"
)

// Rename changes the name of the disk mounted at mount (Finder shows it).
func Rename(mount, name string) error {
	out, err := exec.Command("diskutil", "rename", mount, name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("the disk could not be renamed: %s", strings.TrimSpace(string(out)))
	}
	Forget()
	return nil
}
