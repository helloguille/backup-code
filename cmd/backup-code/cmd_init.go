package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/helloguille/backup-code/internal/cfg"
	"github.com/helloguille/backup-code/internal/ops"
)

func init() {
	var generate bool
	cmd := &cobra.Command{
		Use:   "init <storage>",
		Short: "Create the encrypted repository on a storage",
		Long: `Create the repository on a storage defined in the config. The password is
stored in the system keyring: the macOS Keychain, Windows Credential Manager,
or the Secret Service on Linux (service "backup-code", account = storage name).

Keep a copy of the password somewhere safe, such as a password manager:
without it the backups cannot be decrypted by anyone, including you.`,
		Args: needArgs(1, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := loadConfig()
			if err != nil {
				return err
			}
			if _, ok := c.Storages[args[0]]; !ok {
				return fmt.Errorf("no storage called %q in %s (have: %s); add it there first",
					args[0], cfg.Path(), strings.Join(c.StorageNames(), ", "))
			}
			var pw string
			fromEnv := cfg.Env("PASSWORD") != ""
			switch {
			case fromEnv:
				pw = cfg.Env("PASSWORD")
			case generate:
				b := make([]byte, 24)
				_, _ = rand.Read(b)
				pw = base64.RawURLEncoding.EncodeToString(b)
			default:
				if pw, err = askPassword(); err != nil {
					return err
				}
			}
			loc, err := ops.Init(cmd.Context(), c, args[0], pw)
			if err != nil {
				return err
			}
			fmt.Printf("created repository at %s\n", loc)
			if fromEnv {
				fmt.Println("password taken from BACKUP_CODE_PASSWORD; not saved to the Keychain")
			} else if err := cfg.StorePassword(args[0], pw); err != nil {
				fmt.Printf("WARNING: could not save the password to the Keychain: %v\n", err)
			} else {
				fmt.Printf("password saved to the Keychain (service backup-code, account %s)\n", args[0])
			}
			if generate {
				fmt.Printf("\n  password: %s\n\nSave it in your password manager now; it is shown only once.\n", pw)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&generate, "generate", false, "generate a strong random password and print it once")
	root.AddCommand(cmd)
}

func askPassword() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("no terminal to ask for a password: use --generate or set BACKUP_CODE_PASSWORD")
	}
	fmt.Print("new repository password: ")
	a, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", err
	}
	fmt.Print("again: ")
	b, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		return "", err
	}
	if string(a) != string(b) {
		return "", errors.New("passwords do not match")
	}
	if len(a) < 10 {
		return "", errors.New("use at least 10 characters (or --generate)")
	}
	return string(a), nil
}
