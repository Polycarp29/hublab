package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"labhub/internal/auth"
	"labhub/internal/store"
)

// setPassword implements "labhub-api set-password [-data DIR] USERNAME". The
// password comes from stdin, never an argument: arguments show up in the
// process list and shell history. It works while the hub is running.
func setPassword(args []string) {
	fs := flag.NewFlagSet("set-password", flag.ExitOnError)
	home, _ := os.UserHomeDir()
	data := fs.String("data", filepath.Join(home, ".local/share/labhub"), "the hub's data directory")
	fs.Parse(args)
	if fs.NArg() != 1 {
		log.Fatal("usage: labhub-api set-password [-data DIR] USERNAME")
	}
	// Check first: opening would create an empty database in a wrong folder.
	if _, err := os.Stat(filepath.Join(*data, "labhub.db")); err != nil {
		log.Fatalf("no labhub database in %s (use -data)", *data)
	}
	st, err := store.Open(*data)
	if err != nil {
		log.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	u, err := st.UserByName(ctx, fs.Arg(0))
	if errors.Is(err, store.ErrNotFound) {
		log.Fatalf("there is no user called %q", fs.Arg(0))
	}
	if err != nil {
		log.Fatal(err)
	}

	fmt.Fprintf(os.Stderr, "New password for %s: ", u.Username)
	tty := func(mode string) { c := exec.Command("stty", mode); c.Stdin = os.Stdin; c.Run() }
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		tty("-echo")
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if fi, err := os.Stdin.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		tty("echo")
	}
	fmt.Fprintln(os.Stderr)
	pw := strings.TrimRight(line, "\r\n")
	if len(pw) < 8 {
		if err != nil && pw == "" {
			log.Fatal("no password given")
		}
		log.Fatal("the password must be at least 8 characters")
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		log.Fatal(err)
	}
	if err := st.SetPassword(ctx, u.ID, hash); err != nil {
		log.Fatal(err)
	}
	if err := st.AddAudit(ctx, store.Event{User: "system", Event: "security", Details: "Password of " + u.Username + " changed from the command line"}); err != nil {
		log.Printf("audit: %v", err)
	}
	fmt.Fprintln(os.Stderr, "Password changed.")
}
