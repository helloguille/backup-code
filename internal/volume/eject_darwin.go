package volume

import (
	"fmt"
	"os/exec"
	"strings"
)

// Eject unmounts the disk mounted at mount so it can be unplugged, as
// Finder's eject does.
func Eject(mount string) error {
	out, err := exec.Command("diskutil", "eject", mount).CombinedOutput()
	Forget()
	if err != nil {
		return fmt.Errorf("the disk could not be ejected (a program may be using it): %s", strings.TrimSpace(string(out)))
	}
	return nil
}
