package collie

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"
)

const ledgerCLIUsage = "usage: collie ledger add --kind todo|decision --re ENTRY [--task TASK] [text|-] | list [--kind KIND] [--re ENTRY] [--open] [--limit N] | done ID"

func cliLedger(args []string) error {
	root := flag.NewFlagSet("ledger", flag.ContinueOnError)
	root.Usage = func() { fmt.Fprintln(root.Output(), ledgerCLIUsage) }
	if err := root.Parse(args); err != nil {
		return cliFlagHelpNil(err)
	}
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	switch root.Arg(0) {
	case "add":
		return cliLedgerAdd(dir, root.Args()[1:])
	case "list":
		return cliLedgerList(dir, root.Args()[1:])
	case "done":
		return cliLedgerDone(dir, root.Args()[1:])
	default:
		return errors.New(ledgerCLIUsage)
	}
}

func cliLedgerAdd(dir string, args []string) error {
	fs := flag.NewFlagSet("ledger add", flag.ContinueOnError)
	kind := fs.String("kind", "", "todo or decision")
	re := fs.String("re", "", "human message ID this records (required)")
	task := fs.String("task", "", "related task file or slug")
	force := cliTextFlags(fs, "ledger add")
	if err := parseArgs(fs, args); err != nil {
		return cliFlagHelpNil(err)
	}
	text, err := textArg(fs.Args(), os.Stdin, isTerminal(os.Stdin), !*force)
	if err != nil {
		return err
	}
	entry, err := addLedgerEntry(dir, *kind, *re, *task, text, time.Now())
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(entry)
}

func cliLedgerList(dir string, args []string) error {
	fs := flag.NewFlagSet("ledger list", flag.ContinueOnError)
	kind := fs.String("kind", "", "filter by todo or decision")
	re := fs.String("re", "", "filter by human message ID")
	open := fs.Bool("open", false, "only open todos")
	limit := fs.Int("limit", 50, "maximum entries, newest first; 0 means all")
	if err := parseArgs(fs, args); err != nil {
		return cliFlagHelpNil(err)
	}
	if fs.NArg() != 0 || *limit < 0 || *kind != "" && *kind != "todo" && *kind != "decision" {
		return errors.New("usage: collie ledger list [--kind todo|decision] [--re ENTRY] [--open] [--limit N]")
	}
	source := normalizeLedgerMessageID(*re)
	reProvided := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "re" {
			reProvided = true
		}
	})
	if reProvided && source == "" {
		return errors.New("human message ID is required")
	}
	ledger, err := loadLedger(dir)
	if err != nil {
		return err
	}
	entries := selectLedgerEntries(ledger, *kind, source, *open, *limit)
	return json.NewEncoder(os.Stdout).Encode(humanLedger{Entries: entries})
}

func cliLedgerDone(dir string, args []string) error {
	fs := flag.NewFlagSet("ledger done", flag.ContinueOnError)
	if err := parseArgs(fs, args); err != nil {
		return cliFlagHelpNil(err)
	}
	if fs.NArg() != 1 {
		return errors.New("usage: collie ledger done ID")
	}
	entry, err := resolveLedgerEntry(dir, fs.Arg(0), time.Now())
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(entry)
}
