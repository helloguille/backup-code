// Package sys holds the few things that differ between macOS, Linux and
// Windows: the text editor and the system's name.
package sys

import (
	"bufio"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
)

// EditorCommand opens file in the user's editor: $VISUAL or $EDITOR (which
// may carry arguments, like "code --wait"), else vi, or Notepad on Windows.
func EditorCommand(file string) *exec.Cmd {
	ed := os.Getenv("VISUAL")
	if ed == "" {
		ed = os.Getenv("EDITOR")
	}
	if runtime.GOOS == "windows" {
		if ed == "" {
			ed = "notepad"
		}
		if _, err := exec.LookPath(ed); err == nil { // one program, even with spaces in its path
			return exec.Command(ed, file)
		}
		f := strings.Fields(ed) // a program with arguments, like "code --wait"
		return exec.Command(f[0], append(f[1:], file)...)
	}
	if ed == "" {
		ed = "vi"
	}
	// through the shell, so quoting and arguments in $EDITOR work
	return exec.Command("sh", "-c", ed+` "$1"`, "sh", file)
}

// Name describes this system, e.g. "macOS 14.1.2", "Ubuntu 24.04.1 LTS",
// "Windows 10.0.22631".
var Name = sync.OnceValue(func() string {
	switch runtime.GOOS {
	case "darwin":
		if v, err := exec.Command("sw_vers", "-productVersion").Output(); err == nil {
			return "macOS " + strings.TrimSpace(string(v))
		}
		return "macOS"
	case "linux":
		if f, err := os.Open("/etc/os-release"); err == nil {
			defer f.Close()
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
					return "Linux, " + strings.Trim(v, `"`)
				}
			}
		}
		return "Linux"
	case "windows":
		if v, err := exec.Command("cmd", "/c", "ver").Output(); err == nil {
			return strings.TrimSpace(string(v))
		}
		return "Windows"
	}
	return runtime.GOOS
})

// OpenFolder shows a folder in the file manager: Finder, Explorer, or the
// desktop's default (xdg-open).
func OpenFolder(dir string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", dir).Start()
	case "windows":
		return exec.Command("explorer", dir).Start()
	}
	return exec.Command("xdg-open", dir).Start()
}

// FileManager is what the system calls the program that shows disks and
// folders, for messages: Finder, Explorer, or "your file manager".
func FileManager() string {
	switch runtime.GOOS {
	case "darwin":
		return "Finder"
	case "windows":
		return "Explorer"
	}
	return "your file manager"
}
