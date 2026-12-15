package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/helloguille/bak/internal/assistant"
	"github.com/spf13/cobra"
)

func init() {
	root.AddCommand(&cobra.Command{
		Use:   "ask <question>",
		Short: "Ask the assistant once, in the terminal",
		Long: `Ask the built-in assistant (Claude) a question about your backups.
Proposed changes are shown as a diff and need a "y". Jobs can only be started
from the dashboard (bak).

Sign in once with "ant auth login", or set ANTHROPIC_API_KEY.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := bufio.NewReader(os.Stdin)
			a := assistant.New(assistant.Hooks{
				Approve: func(ap assistant.Approval) assistant.Decision {
					fmt.Printf("\n\033[1m%s\033[0m\n%s\n%s\n  1. Yes\n  2. No, and tell Claude what to do differently\n> ", ap.Title, ap.Detail, ap.Question)
					line, _ := in.ReadString('\n')
					line = strings.ToLower(strings.TrimSpace(line))
					if line == "1" || strings.HasPrefix(line, "y") {
						return assistant.Decision{Yes: true}
					}
					fmt.Print("what should Claude do instead? (enter to skip) ")
					note, _ := in.ReadString('\n')
					return assistant.Decision{Note: strings.TrimSpace(note)}
				},
				Step: func(s assistant.Step) {
					switch s.Kind {
					case "call":
						fmt.Fprintf(os.Stderr, "\033[32m●\033[0m \033[1m%s\033[0m\033[2m(%s)\033[0m\n", s.Tool, s.Args)
					case "result":
						fmt.Fprintf(os.Stderr, "  \033[2m⎿  %s\033[0m\n", s.Text)
					case "usage":
						fmt.Fprintf(os.Stderr, "\033[2m%s\033[0m\n", s.Text)
					}
				},
			})
			out, err := a.Ask(cmd.Context(), strings.Join(args, " "))
			if out != "" {
				fmt.Println("\n" + out)
			}
			return err
		},
	})
}
