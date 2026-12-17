package main

// One layout for every command's help, and for the error when arguments are
// missing: what it does, usage, each argument with the values your config
// has, options, and examples written with your own set and storage names.

import (
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/helloguille/backup-code/internal/cfg"
)

// commandGroups orders the root command list by what you want to do.
var commandGroups = []struct {
	title string
	names []string
}{
	{"Back up", []string{"backup", "preview", "migrate"}},
	{"Look and restore", []string{"snapshots", "diff", "restore"}},
	{"Set up", []string{"config", "init", "disk", "storage", "policy", "schedule"}},
	{"Keep healthy", []string{"check", "forget", "manifest"}},
}

type palette struct{ head, name, dim lipgloss.Style }

// paletteFor colours only when w is a terminal.
func paletteFor(w io.Writer) palette {
	r := lipgloss.NewRenderer(w)
	return palette{
		head: r.NewStyle().Bold(true),
		name: r.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#5B3FD1", Dark: "#B4A1FF"}),
		dim:  r.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#8A8AA0", Dark: "#6E6E86"}),
	}
}

func init() {
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		fmt.Fprint(cmd.OutOrStdout(), helpPage(cmd, paletteFor(os.Stdout), true))
	})
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return usageError(cmd, err.Error())
	})
}

// usageErr is an error that already says everything, help included.
type usageErr struct{ text string }

func (e usageErr) Error() string { return e.text }

// usageError explains a wrong command line with the short help page.
func usageError(cmd *cobra.Command, problem string) error {
	p := paletteFor(os.Stderr)
	text := p.head.Render(cmd.CommandPath()+": "+problem) + "\n" + helpPage(cmd, p, false)
	if hasOptions(cmd) {
		text += "\n" + p.dim.Render(cmd.CommandPath()+" --help shows every option") + "\n"
	}
	return usageErr{text}
}

// printError writes err for the terminal, help included for usage errors.
func printError(err error) {
	var u usageErr
	if errors.As(err, &u) {
		fmt.Fprint(os.Stderr, u.text)
		return
	}
	fmt.Fprintln(os.Stderr, cfg.Name+":", err)
}

// argRE finds the arguments in a Use line: <required>, [optional], [many...].
var argRE = regexp.MustCompile(`([<\[])([a-z-]+)(\.\.\.)?[>\]]`)

type argSpec struct {
	name           string
	optional, many bool
}

func argsOf(cmd *cobra.Command) []argSpec {
	var out []argSpec
	seen := map[string]bool{}
	for _, m := range argRE.FindAllStringSubmatch(cmd.Use, -1) {
		if !seen[m[2]] {
			seen[m[2]] = true
			out = append(out, argSpec{m[2], m[1] == "[", m[3] != ""})
		}
	}
	return out
}

// needArgs is cobra.RangeArgs with an error that shows what goes where.
func needArgs(min, max int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		switch {
		case len(args) < min:
			var missing []string
			for _, a := range argsOf(cmd)[len(args):min] {
				missing = append(missing, "<"+a.name+">")
			}
			return usageError(cmd, "missing "+strings.Join(missing, " and "))
		case len(args) > max:
			return usageError(cmd, fmt.Sprintf("takes at most %d argument%s, got %d", max, plural(max), len(args)))
		}
		return nil
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// helpPage renders a command's help; short leaves out the description,
// options and subcommands, for errors.
func helpPage(cmd *cobra.Command, p palette, full bool) string {
	c, _ := cfg.Load() // read-only: help must not tidy anything
	var b strings.Builder
	section := func(title string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n%s\n%s\n", p.head.Render(title), strings.Join(lines, "\n"))
		}
	}
	if full {
		if cmd.HasParent() {
			b.WriteString(p.head.Render(sentence(cmd.Short)) + "\n")
		}
		if cmd.Long != "" {
			if cmd.HasParent() {
				b.WriteString("\n")
			}
			b.WriteString(cmd.Long + "\n")
		}
	}
	section("Usage", usageLines(cmd, p))
	section("Arguments", argumentLines(cmd, c, p))
	if full {
		section("Options", optionLines(cmd, p))
	}
	section("Examples", exampleLines(cmd, c, p))
	if full {
		if !cmd.HasParent() {
			for _, g := range commandGroups {
				section(g.title, commandLines(cmd, g.names, p))
			}
			section("Other", commandLines(cmd, ungrouped(cmd), p))
			section("Files", table([][2]string{{"config", cfg.Path()}, {"state", cfg.StateDir()}}, p.dim, lipgloss.NewStyle()))
			fmt.Fprintf(&b, "\n%s\n", p.dim.Render(cfg.Name+" <command> --help tells more about each command"))
		} else {
			section("Commands", commandLines(cmd, nil, p))
		}
	}
	return b.String()
}

func sentence(s string) string {
	if s == "" || strings.HasSuffix(s, ".") {
		return s
	}
	return s + "."
}

func usageLines(cmd *cobra.Command, p palette) []string {
	var lines []string
	opts := ""
	if hasOptions(cmd) {
		opts = " " + p.dim.Render("[options]")
	}
	if cmd.Runnable() {
		line := cmd.CommandPath()
		if _, rest, ok := strings.Cut(cmd.Use, " "); ok {
			line += " " + rest
		}
		lines = append(lines, "  "+line+opts)
	}
	if cmd.HasAvailableSubCommands() {
		lines = append(lines, "  "+cmd.CommandPath()+" <command>")
	}
	return lines
}

// table aligns two columns, indented by two spaces.
func table(rows [][2]string, left, right lipgloss.Style) []string {
	w := 0
	for _, r := range rows {
		w = max(w, lipgloss.Width(r[0]))
	}
	var lines []string
	for _, r := range rows {
		pad := strings.Repeat(" ", w-lipgloss.Width(r[0])+3)
		lines = append(lines, strings.TrimRight("  "+left.Render(r[0])+pad+right.Render(r[1]), " "))
	}
	return lines
}

func argumentLines(cmd *cobra.Command, c *cfg.Config, p palette) []string {
	var rows [][2]string
	for _, a := range argsOf(cmd) {
		d := argDesc(cmd, a, c)
		switch {
		case a.optional && cmd.Name() == "diff":
			d += p.dim.Render(" (asked for when left out)")
		case a.optional && !strings.Contains(d, "default"):
			d += p.dim.Render(" (optional)")
		}
		rows = append(rows, [2]string{a.name, d})
	}
	return table(rows, p.name, lipgloss.NewStyle())
}

// argDesc says what an argument is and which values the config has for it.
func argDesc(cmd *cobra.Command, a argSpec, c *cfg.Config) string {
	oneOf := func(what string, names []string, none string) string {
		if c == nil {
			return what + " from the config (" + cfg.Name + " config)"
		}
		if len(names) == 0 {
			return what + ": " + none
		}
		return what + ": " + strings.Join(names, ", ")
	}
	var sets, disks []string
	if c != nil {
		sets, disks = keys(c.Sets), c.DiskNames()
	}
	storages := func() []string {
		if c == nil {
			return nil
		}
		return c.StorageNames()
	}
	switch a.name {
	case "set":
		if a.many {
			return oneOf("sets to back up (default: all)", sets, "none yet, add one with "+cfg.Name+" config")
		}
		return oneOf("a set", sets, "none yet, add one with "+cfg.Name+" config")
	case "storage":
		if a.many {
			return oneOf("storages (default: every connected one)", storages(), "none yet")
		}
		return oneOf("a storage", storages(), "none yet, add one with "+cfg.Name+" config or "+cfg.Name+" disk")
	case "old":
		return oneOf("the storage to rename", storages(), "none yet")
	case "new":
		return "its new name; a storage alone on a disk renames the disk too"
	case "snapshot":
		return "a snapshot ID (" + cfg.Name + " snapshots lists them), or latest, latest~1, … with --set"
	case "from", "to":
		return "the snapshot to compare " + a.name + ": an ID, or latest, latest~1, … with --set"
	case "folder":
		return "a folder, e.g. ~/code/shop (" + cfg.Name + " policy list finds the ones with rules)"
	case "mountpoint":
		return "where the disk is mounted, e.g. /Volumes/RED (default: list the disks you can add)"
	case "name":
		if cmd.Name() == "rm" {
			return oneOf("a registered disk", disks, "none registered yet")
		}
		return "the disk's name, which its storage shares (another name renames the disk)"
	}
	return ""
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func optionLines(cmd *cobra.Command, p palette) []string {
	var rows [][2]string
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden || f.Name == "help" || f.Name == "version" {
			return
		}
		name, usage := pflag.UnquoteUsage(f)
		left := "    --" + f.Name
		if f.Shorthand != "" {
			left = "-" + f.Shorthand + ", --" + f.Name
		}
		if name != "" && f.Value.Type() != "bool" {
			left += " " + name
		}
		if d := f.DefValue; d != "" && d != "false" && d != "0" && d != "[]" {
			usage += p.dim.Render(" (default " + d + ")")
		}
		rows = append(rows, [2]string{left, usage})
	})
	return table(rows, p.name, lipgloss.NewStyle())
}

// exampleLines fills {set}, {storage} and {disk} with names from the config,
// and dims the comment after the command.
func exampleLines(cmd *cobra.Command, c *cfg.Config, p palette) []string {
	if cmd.Example == "" {
		return nil
	}
	set, storage, disk := exampleNames(c)
	r := strings.NewReplacer("{set}", set, "{storage}", storage, "{disk}", disk)
	var rows [][2]string
	for _, line := range strings.Split(cmd.Example, "\n") {
		command, comment, _ := strings.Cut(r.Replace(line), "  #")
		rows = append(rows, [2]string{strings.TrimSpace(command), strings.TrimSpace(comment)})
	}
	if fits(table(rows, lipgloss.NewStyle(), p.dim)) {
		return table(rows, lipgloss.NewStyle(), p.dim)
	}
	// Too wide for a column of comments: each comment goes above its command.
	var lines []string
	for _, r := range rows {
		if r[1] != "" {
			lines = append(lines, "  "+p.dim.Render("# "+r[1]))
		}
		lines = append(lines, "  "+r[0])
	}
	return lines
}

// exampleNames picks a set, a storage it goes to and a disk, from the
// config when it has them.
func exampleNames(c *cfg.Config) (set, storage, disk string) {
	set, storage, disk = "projects", "ssd", "RED"
	if c == nil {
		return
	}
	if ss := keys(c.Sets); len(ss) > 0 {
		set = ss[0]
		if ts := keys(c.Sets[set].Targets); len(ts) > 0 {
			storage = ts[0]
		}
	} else if ss := c.StorageNames(); len(ss) > 0 {
		storage = ss[0]
	}
	if ds := c.DiskNames(); len(ds) > 0 {
		disk = ds[0]
	}
	return shellWord(set), shellWord(storage), shellWord(disk)
}

// shellWord quotes a name the shell would split.
func shellWord(s string) string {
	if strings.ContainsAny(s, " '\"$`\\&;|()<>*?!#~") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

func commandLines(cmd *cobra.Command, names []string, p palette) []string {
	subs := map[string]*cobra.Command{}
	for _, s := range cmd.Commands() {
		if s.IsAvailableCommand() || s.Name() == "help" {
			subs[s.Name()] = s
		}
	}
	if names == nil {
		names = keys(subs)
	}
	var rows [][2]string
	for _, n := range names {
		if s := subs[n]; s != nil {
			rows = append(rows, [2]string{n, s.Short})
		}
	}
	return table(rows, p.name, lipgloss.NewStyle())
}

// ungrouped lists the root commands no group names, such as help.
func ungrouped(cmd *cobra.Command) []string {
	grouped := map[string]bool{}
	for _, g := range commandGroups {
		for _, n := range g.names {
			grouped[n] = true
		}
	}
	var out []string
	for _, s := range cmd.Commands() {
		if (s.IsAvailableCommand() || s.Name() == "help") && !grouped[s.Name()] {
			out = append(out, s.Name())
		}
	}
	return out
}

// fits says whether lines fit the terminal (100 columns when not one).
func fits(lines []string) bool {
	width := 100
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		width = w
	}
	for _, l := range lines {
		if lipgloss.Width(l) > width {
			return false
		}
	}
	return true
}

func hasOptions(cmd *cobra.Command) bool {
	n := 0
	cmd.LocalFlags().VisitAll(func(f *pflag.Flag) {
		if !f.Hidden && f.Name != "help" && f.Name != "version" {
			n++
		}
	})
	return n > 0
}
